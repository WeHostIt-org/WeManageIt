package startpage

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Status is a tile's state: up, degraded, down, maintenance or unknown.
type Status struct {
	State string `json:"state"`
	// LatencyMs is the last check's response time.
	LatencyMs *int `json:"latencyMs"`
	// Since is when the state last changed.
	Since *time.Time `json:"since"`
}

// WidgetItem is one line of a widget.
type WidgetItem struct {
	Label  string     `json:"label"`
	Detail string     `json:"detail"`
	Tone   string     `json:"tone"`
	At     *time.Time `json:"at"`
}

// WidgetMeters is how full one server is.
type WidgetMeters struct {
	Name   string  `json:"name"`
	Meters []Meter `json:"meters"`
}

// Meter is a value from 0 to 100 percent, with the server's own thresholds.
type Meter struct {
	Label    string  `json:"label"`
	Value    float64 `json:"value"`
	Warning  float64 `json:"warning"`
	Critical float64 `json:"critical"`
}

// WidgetEvent is something in the calendar widget. The browser puts it on
// its day, in the viewer's own time zone.
type WidgetEvent struct {
	Label  string    `json:"label"`
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
	Freeze bool      `json:"freeze"`
}

// WidgetView is what a widget shows now.
type WidgetView struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
	// State is ok, or unavailable when the viewer may not read it or this
	// edition has no such part.
	State   string       `json:"state"`
	Tone    string       `json:"tone"`
	Summary string       `json:"summary"`
	Items   []WidgetItem `json:"items"`
	// Servers is filled for gauges, and Events for the calendar.
	Servers []WidgetMeters `json:"servers"`
	Events  []WidgetEvent  `json:"events"`
}

// Live is the part of a page that changes by itself.
type Live struct {
	// Version is the page's; a newer one than what is shown means the page
	// was edited.
	Version  int               `json:"version"`
	Statuses map[string]Status `json:"statuses"`
	// Auto are the tiles of installed apps that are not on the page.
	Auto    []Tile       `json:"auto"`
	Widgets []WidgetView `json:"widgets"`
	At      time.Time    `json:"at"`
}

// reader calls Core's API as one viewer.
type reader func(path string, out any) error

func (m *Module) as(ctx context.Context, u platform.User) reader {
	return func(path string, out any) error {
		if m.API == nil {
			return errors.New("unavailable")
		}
		ctx, cancel := context.WithTimeout(platform.WithUser(ctx, u), 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, "GET", "http://core"+path, bytes.NewReader(nil))
		if err != nil {
			return err
		}
		rec := httptest.NewRecorder()
		m.API.ServeHTTP(rec, req)
		if rec.Code != 200 {
			return errors.New("unavailable")
		}
		return json.Unmarshal(rec.Body.Bytes(), out)
	}
}

type monitor struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Type   string          `json:"type"`
	Active bool            `json:"active"`
	Spec   json.RawMessage `json:"spec"`
	State  struct {
		Status     string     `json:"status"`
		LatencyMs  *int       `json:"latencyMs"`
		LastChange *time.Time `json:"lastChange"`
	} `json:"state"`
}

func (x monitor) url() string {
	var s struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(x.Spec, &s)
	return s.URL
}

func (x monitor) status() Status {
	s := Status{"unknown", x.State.LatencyMs, x.State.LastChange}
	switch x.State.Status {
	case "up", "down", "maintenance":
		s.State = x.State.Status
	case "pending":
		s.State = "degraded"
	}
	return s
}

// site is an address's scheme, host and port, to match a tile to a monitor.
func site(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return u.Scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// see reads what a page shows now as one viewer.
func (m *Module) see(ctx context.Context, p Page, read reader) Live {
	out := Live{Version: p.Version, Statuses: map[string]Status{}, Auto: []Tile{}, Widgets: make([]WidgetView, len(p.Definition.Widgets)), At: time.Now().UTC()}
	var monitors []monitor
	known := read("/api/uptime/monitors", &monitors) == nil
	var wg sync.WaitGroup
	for i, w := range p.Definition.Widgets {
		wg.Go(func() { out.Widgets[i] = view(w, read, monitors, known) })
	}
	wg.Wait()
	if p.Definition.Auto {
		out.Auto = m.auto(ctx, p, read)
	}
	byID, bySite := map[string]monitor{}, map[string]monitor{}
	for _, x := range monitors {
		byID[x.ID] = x
		if s := site(x.url()); s != "" {
			if _, ok := bySite[s]; !ok {
				bySite[s] = x
			}
		}
	}
	set := func(t Tile) {
		x, ok := byID[t.MonitorID]
		if !ok && t.MonitorID == "" {
			x, ok = bySite[site(t.URL)]
		}
		if ok {
			out.Statuses[t.ID] = x.status()
		} else if t.MonitorID != "" {
			out.Statuses[t.ID] = Status{State: "unknown"}
		}
	}
	for _, g := range p.Definition.Groups {
		for _, t := range g.Tiles {
			set(t)
		}
	}
	for _, t := range out.Auto {
		set(t)
	}
	return out
}

// apps are the installed apps on servers the viewer may see.
func (m *Module) apps(ctx context.Context, read reader) []App {
	if m.Apps == nil {
		return nil
	}
	list, err := m.Apps(tenant.AsPlatform(ctx))
	if err != nil || len(list) == 0 {
		return nil
	}
	var servers []struct{ ID string }
	if read("/api/environments", &servers) != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, s := range servers {
		seen[s.ID] = true
	}
	return slices.DeleteFunc(list, func(a App) bool { return !seen[a.EnvironmentID] || CheckLink(a.URL) != nil })
}

func (m *Module) auto(ctx context.Context, p Page, read reader) []Tile {
	have := map[string]bool{}
	for _, g := range p.Definition.Groups {
		for _, t := range g.Tiles {
			have[strings.TrimSuffix(t.URL, "/")] = true
		}
	}
	out := []Tile{}
	for _, a := range m.apps(ctx, read) {
		key := strings.TrimSuffix(a.URL, "/")
		if have[key] || len(out) == maxTiles {
			continue
		}
		have[key] = true
		out = append(out, Tile{ID: "app-" + digest(a.EnvironmentID + "/" + a.Name)[:16], Title: a.App, URL: a.URL, Note: a.Name, Icon: a.Icon, MonitorID: a.MonitorID})
	}
	return out
}

const (
	widgetItems   = 6
	widgetServers = 4
	widgetEvents  = 300
)

func view(w Widget, read reader, monitors []monitor, known bool) WidgetView {
	v := WidgetView{Kind: w.Kind, Title: w.Title, State: "ok", Tone: "neutral", Items: []WidgetItem{}, Servers: []WidgetMeters{}, Events: []WidgetEvent{}}
	add := func(i WidgetItem) {
		if len(v.Items) < widgetItems {
			v.Items = append(v.Items, i)
		}
	}
	missing := func() WidgetView {
		v.State, v.Summary = "unavailable", "Not available to you here"
		return v
	}
	switch w.Kind {
	case "announcement":
		v.Summary = w.Text
	case "services":
		if !known {
			return missing()
		}
		count := map[string]int{}
		for _, state := range []string{"down", "degraded", "maintenance", "unknown", "up"} {
			for _, x := range monitors {
				if x.Type == "group" || !x.Active || x.status().State != state {
					continue
				}
				count[state]++
				if state == "down" || state == "degraded" {
					add(WidgetItem{x.Name, map[string]string{"down": "Down", "degraded": "Checking again"}[state], map[string]string{"down": "bad", "degraded": "warn"}[state], x.State.LastChange})
				}
			}
		}
		parts := []string{fmt.Sprintf("%d up", count["up"])}
		for _, x := range [][2]string{{"down", "down"}, {"degraded", "being checked again"}, {"maintenance", "in maintenance"}, {"unknown", "not known"}} {
			if count[x[0]] > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", count[x[0]], x[1]))
			}
		}
		v.Summary = strings.Join(parts, ", ")
		switch {
		case count["down"] > 0:
			v.Tone = "bad"
		case count["degraded"] > 0:
			v.Tone = "warn"
		case count["up"] > 0:
			v.Tone = "good"
		}
	case "alerts":
		var list []struct {
			Title, Level, ResourceName string
			StartedAt                  time.Time
		}
		if read("/api/alerts?state=open&limit=100", &list) != nil {
			return missing()
		}
		v.Summary = plural(len(list), "open alert", "open alerts")
		if len(list) == 100 {
			v.Summary = "100 or more open alerts"
		}
		if len(list) == 0 {
			v.Summary, v.Tone = "No open alerts", "good"
		}
		for _, a := range list {
			tone := "warn"
			switch a.Level {
			case "critical", "error":
				tone, v.Tone = "bad", "bad"
			case "info":
				tone = "neutral"
			}
			if tone == "warn" && v.Tone == "neutral" {
				v.Tone = "warn"
			}
			add(WidgetItem{a.Title, a.ResourceName, tone, &a.StartedAt})
		}
	case "changes":
		now := time.Now().UTC().Truncate(time.Minute)
		var cal struct {
			Planned []struct {
				Label, Conflict string
				At              time.Time
			}
			Freezes []struct {
				Title    string
				From, To time.Time
			}
		}
		if read("/api/changes/calendar?from="+now.Format("2006-01-02T15:04:05Z")+"&to="+now.AddDate(0, 0, 7).Format("2006-01-02T15:04:05Z"), &cal) != nil {
			return missing()
		}
		items := []WidgetItem{}
		for _, f := range cal.Freezes {
			detail := "Change freeze"
			if !f.From.After(now) {
				detail = "Change freeze, on now"
			}
			items = append(items, WidgetItem{f.Title, detail, "warn", &f.From})
		}
		for _, c := range cal.Planned {
			if !c.At.Before(now) {
				items = append(items, WidgetItem{c.Label, "", "neutral", &c.At})
			}
		}
		slices.SortStableFunc(items, func(a, b WidgetItem) int { return a.At.Compare(*b.At) })
		v.Summary = plural(len(items), "change in the next 7 days", "changes in the next 7 days")
		if len(items) == 0 {
			v.Summary = "Nothing planned in the next 7 days"
		}
		for _, i := range items {
			add(i)
		}
	case "calendar":
		// A month with the days around it, in any time zone.
		now := time.Now().UTC()
		first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		from, to := first.AddDate(0, 0, -8), first.AddDate(0, 1, 15)
		var cal struct {
			Planned []struct {
				Label string
				At    time.Time
				Until *time.Time
			}
			Freezes []struct {
				Title    string
				From, To time.Time
			}
		}
		if read("/api/changes/calendar?sources=planned&from="+from.Format(time.RFC3339)+"&to="+to.Format(time.RFC3339), &cal) != nil {
			return missing()
		}
		coming := 0
		for _, f := range cal.Freezes {
			v.Events = append(v.Events, WidgetEvent{f.Title, f.From, f.To, true})
		}
		for _, c := range cal.Planned {
			e := WidgetEvent{Label: c.Label, From: c.At, To: c.At}
			if c.Until != nil {
				e.To = *c.Until
			}
			v.Events = append(v.Events, e)
		}
		slices.SortStableFunc(v.Events, func(a, b WidgetEvent) int { return a.From.Compare(b.From) })
		for _, e := range v.Events {
			if !e.To.Before(now) {
				coming++
			}
		}
		// The nearest ones are kept when there are too many.
		if over := len(v.Events) - widgetEvents; over > 0 {
			past := slices.IndexFunc(v.Events, func(e WidgetEvent) bool { return !e.To.Before(now) })
			if past < 0 {
				past = len(v.Events)
			}
			v.Events = v.Events[min(over, past):]
			v.Events = v.Events[:min(widgetEvents, len(v.Events))]
		}
		v.Summary = plural(coming, "change planned", "changes planned")
		if coming == 0 {
			v.Summary = "Nothing planned"
		}
	case "gauges":
		var list []struct {
			Name   string
			Latest *struct {
				CPU                                          float64
				MemoryUsed, MemoryTotal, DiskUsed, DiskTotal int64
			}
			Thresholds struct {
				CPUWarning, CPUCritical, MemoryWarning, MemoryCritical, DiskWarning, DiskCritical float64
			}
		}
		if read("/api/monitoring", &list) != nil {
			return missing()
		}
		share := func(used, total int64) float64 {
			if total <= 0 {
				return 0
			}
			return min(100, 100*float64(used)/float64(total))
		}
		// How near the fullest part of a server is to its limit.
		near := map[string]float64{}
		full := 0
		for _, s := range list {
			if s.Latest == nil {
				continue
			}
			t := s.Thresholds
			x := WidgetMeters{s.Name, []Meter{
				{"Processor", min(100, max(0, s.Latest.CPU)), t.CPUWarning, t.CPUCritical},
				{"Memory", share(s.Latest.MemoryUsed, s.Latest.MemoryTotal), t.MemoryWarning, t.MemoryCritical},
				{"Disk", share(s.Latest.DiskUsed, s.Latest.DiskTotal), t.DiskWarning, t.DiskCritical},
			}}
			warned := false
			for _, m := range x.Meters {
				if m.Critical > 0 {
					near[x.Name] = max(near[x.Name], m.Value/m.Critical)
				}
				if m.Critical > 0 && m.Value >= m.Critical {
					v.Tone, warned = "bad", true
				} else if m.Warning > 0 && m.Value >= m.Warning {
					warned = true
					if v.Tone != "bad" {
						v.Tone = "warn"
					}
				}
			}
			if warned {
				full++
			}
			v.Servers = append(v.Servers, x)
		}
		slices.SortStableFunc(v.Servers, func(a, b WidgetMeters) int { return cmp.Compare(near[b.Name], near[a.Name]) })
		count := len(v.Servers)
		v.Servers = v.Servers[:min(widgetServers, count)]
		switch {
		case count == 0:
			v.Summary = "No server has sent measurements"
		case full == 0:
			v.Summary, v.Tone = "No server is above its warning level", "good"
		default:
			v.Summary = plural(full, "server is", "servers are") + " above the warning level"
		}
	case "news":
		var news struct {
			Version string
			Entries []struct {
				Area, Title string
			}
		}
		if read("/api/me/onboarding/whats-new", &news) != nil {
			return missing()
		}
		v.Summary = "The latest changes"
		if len(news.Version) > 0 && news.Version[0] >= '0' && news.Version[0] <= '9' {
			v.Summary = "You run version " + news.Version
		}
		for _, e := range news.Entries {
			add(WidgetItem{Label: e.Title, Detail: e.Area, Tone: "neutral"})
		}
	case "backups":
		var list []struct {
			Name    string
			Enabled bool
			LastRun *struct {
				Status    string
				StartedAt time.Time
			}
		}
		if read("/api/backup-policies", &list) != nil {
			return missing()
		}
		good, ran := 0, 0
		for _, p := range list {
			if !p.Enabled || p.LastRun == nil {
				continue
			}
			ran++
			switch p.LastRun.Status {
			case "succeeded":
				good++
			case "running", "pending":
				ran--
			default:
				add(WidgetItem{p.Name, "The last backup did not succeed", "bad", &p.LastRun.StartedAt})
			}
		}
		switch {
		case ran == 0:
			v.Summary = "No backups have run"
		case good == ran:
			v.Summary, v.Tone = "Every policy's last backup succeeded", "good"
		default:
			v.Summary, v.Tone = fmt.Sprintf("The last backup of %d of %d policies did not succeed", ran-good, ran), "bad"
		}
	}
	return v
}

func (m *Module) live(w http.ResponseWriter, r *http.Request) {
	p, ok := m.open(w, r, false)
	if !ok {
		return
	}
	platform.JSON(w, 200, m.see(r.Context(), p, m.as(r.Context(), platform.CurrentUser(r))))
}

// Found is something a tile could open.
type Found struct {
	Title string `json:"title"`
	URL   string `json:"url"`
	Icon  string `json:"icon"`
	// Kind is app, container, webview or monitor; Where says where it is.
	Kind      string `json:"kind"`
	Where     string `json:"where"`
	MonitorID string `json:"monitorId"`
}

// discover lists what the person may see that has a web address: installed
// apps, web interfaces of containers and proxy routes, web views and
// monitors.
func (m *Module) discover(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	read := m.as(ctx, platform.CurrentUser(r))
	out, seen := []Found{}, map[string]int{}
	add := func(f Found) {
		key := strings.TrimSuffix(f.URL, "/")
		if CheckLink(f.URL) != nil || strings.HasPrefix(f.URL, "#") {
			return
		}
		if i, ok := seen[key]; ok {
			if out[i].MonitorID == "" {
				out[i].MonitorID = f.MonitorID
			}
			if out[i].Icon == "" {
				out[i].Icon = f.Icon
			}
			return
		}
		if len(out) < 500 {
			seen[key] = len(out)
			out = append(out, f)
		}
	}
	var servers []struct{ ID, Name, Kind string }
	_ = read("/api/environments", &servers)
	names := map[string]string{}
	for _, s := range servers {
		names[s.ID] = s.Name
	}
	for _, a := range m.apps(ctx, read) {
		add(Found{a.App, a.URL, a.Icon, "app", names[a.EnvironmentID], a.MonitorID})
	}
	type web struct {
		Apps []struct {
			Name string
			URLs []struct {
				URL    string
				Likely bool
			}
		}
	}
	found := make([]web, len(servers))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	for i, s := range servers {
		if s.Kind == "kubernetes" || i >= 100 {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			_ = read("/api/environments/"+url.PathEscape(s.ID)+"/web-apps", &found[i])
		})
	}
	wg.Wait()
	for i, f := range found {
		for _, a := range f.Apps {
			for n, u := range a.URLs {
				if u.Likely || (n == 0 && len(a.URLs) == 1) {
					add(Found{Title: a.Name, URL: u.URL, Kind: "container", Where: servers[i].Name})
				}
			}
		}
	}
	var boards []struct {
		Name  string
		Items []struct{ Title, URL, Icon string }
	}
	_ = read("/api/web-views/boards", &boards)
	for _, b := range boards {
		for _, i := range b.Items {
			add(Found{Title: i.Title, URL: i.URL, Icon: safeIcon(i.Icon), Kind: "webview", Where: b.Name})
		}
	}
	var monitors []monitor
	_ = read("/api/uptime/monitors", &monitors)
	for _, x := range monitors {
		add(Found{Title: x.Name, URL: x.url(), Kind: "monitor", MonitorID: x.ID})
	}
	platform.JSON(w, 200, out)
}

// Hit is a tile that matches a search.
type Hit struct {
	PageID string `json:"pageId"`
	Page   string `json:"page"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Note   string `json:"note"`
}

func (m *Module) search(w http.ResponseWriter, r *http.Request) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	out := []Hit{}
	if q == "" || len(q) > 200 {
		platform.JSON(w, 200, out)
		return
	}
	u := platform.CurrentUser(r)
	list, err := m.pages(r.Context(), u)
	if err != nil {
		platform.Error(w, 500, "Could not search your Start pages")
		return
	}
	seen, auto := map[string]bool{}, false
	add := func(p Page, t Tile) {
		if len(out) < 8 && !seen[t.URL] && strings.Contains(strings.ToLower(t.Title+" "+t.Note), q) {
			seen[t.URL] = true
			out = append(out, Hit{p.ID, p.Name, t.Title, t.URL, t.Note})
		}
	}
	for _, p := range list {
		for _, g := range p.Definition.Groups {
			for _, t := range g.Tiles {
				add(p, t)
			}
		}
		if p.Definition.Auto && !auto {
			auto = true
			for _, t := range m.auto(r.Context(), p, m.as(r.Context(), u)) {
				add(p, t)
			}
		}
	}
	platform.JSON(w, 200, out)
}

// LookInput asks for an address's title and icon. PageID is the page the
// tile is for, empty for one that is not saved yet.
type LookInput struct {
	URL    string `json:"url"`
	PageID string `json:"pageId"`
}

// mayEdit answers itself unless the person may change the page, or make
// one of their own when there is no page yet.
func (m *Module) mayEdit(w http.ResponseWriter, r *http.Request, id string) bool {
	u := platform.CurrentUser(r)
	if id != "" {
		p, err := m.find(r.Context(), u, id)
		if err != nil {
			platform.Error(w, 404, "Start page not found")
			return false
		}
		if !p.CanEdit {
			platform.Error(w, 403, "Only administrators change shared Start pages")
			return false
		}
		return true
	}
	if u.Role == "admin" {
		return true
	}
	s, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the Start page settings")
		return false
	}
	if !s.OwnPages {
		platform.Error(w, 403, "Administrators turned own Start pages off")
	}
	return s.OwnPages
}

// allowed counts against the page checks a person may ask for in a minute,
// the same ones web views count.
func (m *Module) allowed(w http.ResponseWriter, r *http.Request) bool {
	if m.Allow != nil && !m.Allow(platform.CurrentUser(r).ID) {
		platform.Error(w, 429, "Too many page checks; wait a minute")
		return false
	}
	return true
}

// LookResult fills in a tile.
type LookResult struct {
	Reachable bool   `json:"reachable"`
	Title     string `json:"title"`
	Icon      string `json:"icon"`
	Error     string `json:"error"`
}

// look opens an address through the web views' page check, which refuses
// addresses of this server and of cloud metadata, and private ones unless
// the embed policy allows them. Only people who edit pages may ask, one at
// a time and within the web views' limit a minute: it makes Core connect
// to an address someone typed.
func (m *Module) look(w http.ResponseWriter, r *http.Request) {
	var in LookInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !m.mayEdit(w, r, in.PageID) {
		return
	}
	if err := CheckLink(in.URL); err != nil || strings.HasPrefix(in.URL, "#") {
		platform.Error(w, 400, "Enter a web address that starts with http:// or https://")
		return
	}
	if m.Look == nil {
		platform.Error(w, 404, "This edition does not look at addresses; choose an icon yourself")
		return
	}
	if !m.allowed(w, r) {
		return
	}
	done, ok := m.one(platform.CurrentUser(r).ID)
	if !ok {
		platform.Error(w, 429, "Wait until the last look is done")
		return
	}
	defer done()
	l, err := m.Look(r, in.URL)
	if err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	title := l.Title
	if checkText("", title, 80, false) != nil {
		title = ""
	}
	platform.JSON(w, 200, LookResult{l.Reachable, title, safeIcon(l.Icon), l.Error})
}

// one lets a person run one check at a time.
func (m *Module) one(user string) (func(), bool) {
	m.checkMu.Lock()
	defer m.checkMu.Unlock()
	if m.checking[user] {
		return nil, false
	}
	m.checking[user] = true
	return func() {
		m.checkMu.Lock()
		delete(m.checking, user)
		m.checkMu.Unlock()
	}, true
}

// LinkCheck is one tile's address, tried from Core.
type LinkCheck struct {
	TileID string `json:"tileId"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	// State is ok, failed or skipped.
	State  string `json:"state"`
	Detail string `json:"detail"`
}

func (m *Module) checkLinks(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, ok := m.open(w, r, false)
	if !ok {
		return
	}
	if m.Look == nil {
		platform.Error(w, 404, "This edition does not check links")
		return
	}
	if !m.allowed(w, r) {
		return
	}
	done, ok := m.one(platform.CurrentUser(r).ID)
	if !ok {
		platform.Error(w, 429, "Wait until the last check is done")
		return
	}
	defer done()
	out := []LinkCheck{}
	for _, g := range p.Definition.Groups {
		for _, t := range g.Tiles {
			out = append(out, LinkCheck{TileID: t.ID, Title: t.Title, URL: t.URL})
		}
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i := range out {
		c := &out[i]
		if strings.HasPrefix(c.URL, "#") {
			c.State, c.Detail = "skipped", "A page of WeManageIt"
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			l, err := m.Look(r, c.URL)
			switch {
			case err != nil:
				c.State, c.Detail = "skipped", err.Error()
			case !l.Reachable:
				c.State, c.Detail = "failed", "No answer: "+l.Error
			case l.Status >= 500 || l.Status == 404 || l.Status == 410:
				c.State, c.Detail = "failed", fmt.Sprintf("Answered %d", l.Status)
			default:
				// A sign-in page or a refusal still means the app is there.
				c.State, c.Detail = "ok", fmt.Sprintf("Answered %d", l.Status)
			}
		})
	}
	wg.Wait()
	platform.Audit(m.DB, r, "start.links.check", p.ID, "success")
	platform.JSON(w, 200, out)
}

// Link opens a shared page on a wall screen without signing in, read-only,
// until it expires or is removed.
type Link struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// URL holds the token and is given once.
	URL string `json:"url,omitempty"`
	// Addresses says whether tiles can be opened; without it they show
	// their name and state only.
	Addresses bool       `json:"addresses"`
	CreatedBy string     `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	ExpiresAt time.Time  `json:"expiresAt"`
	SeenAt    *time.Time `json:"seenAt"`
}

// LinkInput makes one.
type LinkInput struct {
	Name      string `json:"name"`
	Days      int    `json:"days"`
	Addresses bool   `json:"addresses"`
}

func (m *Module) shared(w http.ResponseWriter, r *http.Request) (Page, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return Page{}, false
	}
	p, ok := m.open(w, r, true)
	if ok && !p.Shared {
		platform.Error(w, 400, "Only shared Start pages have wall links")
		return p, false
	}
	return p, ok
}

func (m *Module) links(w http.ResponseWriter, r *http.Request) {
	p, ok := m.shared(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT l.id::text,l.name,l.addresses,u.username,l.created_at,l.expires_at,l.seen_at FROM start_links l JOIN users u ON u.id=l.created_by WHERE l.page_id::text=$1 AND l.expires_at>now() ORDER BY l.created_at`, p.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the wall links")
		return
	}
	defer rows.Close()
	out := []Link{}
	for rows.Next() {
		var l Link
		if err := rows.Scan(&l.ID, &l.Name, &l.Addresses, &l.CreatedBy, &l.CreatedAt, &l.ExpiresAt, &l.SeenAt); err != nil {
			platform.Error(w, 500, "Could not read the wall links")
			return
		}
		out = append(out, l)
	}
	platform.JSON(w, 200, out)
}

func digest(s string) string {
	b := sha256.Sum256([]byte(s))
	return hex.EncodeToString(b[:])
}

func (m *Module) addLink(w http.ResponseWriter, r *http.Request) {
	p, ok := m.shared(w, r)
	if !ok {
		return
	}
	var in LinkInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || checkText("", in.Name, 60, false) != nil {
		platform.Error(w, 400, "Give the link a name of up to 60 characters, such as the screen it is for")
		return
	}
	if in.Days < 1 || in.Days > 90 {
		platform.Error(w, 400, "A wall link lasts 1 to 90 days")
		return
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		platform.Error(w, 500, "Could not make the link")
		return
	}
	token := "wms_" + strings.NewReplacer("-", "A", "_", "B").Replace(base64.RawURLEncoding.EncodeToString(b))
	u := platform.CurrentUser(r)
	l := Link{ID: platform.ID(), Name: in.Name, Addresses: in.Addresses, CreatedBy: u.Username, CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().AddDate(0, 0, in.Days)}
	tag, err := m.DB.Exec(r.Context(), `INSERT INTO start_links(id,page_id,name,digest,addresses,created_by,expires_at)
 SELECT $1,$2,$3,$4,$5,$6,$7 WHERE (SELECT count(*) FROM start_links WHERE page_id=$2 AND expires_at>now())<20`, l.ID, p.ID, l.Name, digest(token), l.Addresses, u.ID, l.ExpiresAt)
	if err != nil {
		platform.Error(w, 500, "Could not make the link")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "A page has at most 20 wall links; remove one first")
		return
	}
	// Links that expired are of no use to anyone.
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM start_links WHERE expires_at<now()-interval '30 days'`)
	platform.Audit(m.DB, r, "start.link.create", p.ID+" "+l.ID+" until "+l.ExpiresAt.Format(time.RFC3339), "success")
	base := ""
	if m.Base != nil {
		base = strings.TrimRight(m.Base(r.Context()), "/")
	}
	l.URL = base + "/#/shared/start/" + token
	platform.JSON(w, 201, l)
}

func (m *Module) removeLink(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM start_links WHERE id::text=$1`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not remove the link")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Link not found")
		return
	}
	m.cacheMu.Lock()
	delete(m.cache, r.PathValue("id"))
	m.cacheMu.Unlock()
	platform.Audit(m.DB, r, "start.link.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// WallPage is what a wall link shows: no ids of people, monitors or
// servers, and no addresses unless the link allows them.
type WallPage struct {
	Name       string     `json:"name"`
	Definition Definition `json:"definition"`
	Version    int        `json:"version"`
	ExpiresAt  time.Time  `json:"expiresAt"`
}

type cached struct {
	at   time.Time
	live Live
}

// wallFresh is how long one reading serves every screen of a link.
const wallFresh = 3 * time.Second

type wallLink struct {
	id        string
	addresses bool
	expires   time.Time
	user      platform.User
	page      Page
}

// Limits of the public routes, per address and minute. A screen reads its
// page every five seconds, and several may share an address.
const (
	wallReads  = 600
	wallMisses = 20
)

// window counts by key within the minute that runs.
type window struct {
	mu     sync.Mutex
	start  time.Time
	counts map[string]int
}

// add counts n for a key and returns its count.
func (w *window) add(key string, n int) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.counts == nil || time.Since(w.start) >= time.Minute {
		w.counts, w.start = map[string]int{}, time.Now()
	}
	// Past so many addresses the rest count together, so the map stays
	// small whoever asks.
	if _, ok := w.counts[key]; !ok && len(w.counts) >= 20000 {
		key = ""
	}
	w.counts[key] += n
	return w.counts[key]
}

// token finds a wall link. The page is read as the administrator who made
// the link, while they are still one; every failure answers alike.
func (m *Module) token(w http.ResponseWriter, r *http.Request) (wallLink, bool) {
	var l wallLink
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	from := platform.AddressBucket(platform.ClientIP(r))
	if m.reads.add(from, 1) > wallReads || m.misses.add(from, 0) >= wallMisses {
		w.Header().Set("Retry-After", "60")
		platform.Error(w, 429, "Too many requests; try again in a minute")
		return l, false
	}
	var page string
	err := m.DB.QueryRow(r.Context(), `SELECT l.id::text,l.addresses,l.expires_at,l.page_id::text,u.id::text,u.username,u.role FROM start_links l JOIN users u ON u.id=l.created_by
 WHERE l.digest=$1 AND l.expires_at>now() AND u.status='active' AND u.role='admin'`, digest(r.PathValue("token"))).Scan(&l.id, &l.addresses, &l.expires, &page, &l.user.ID, &l.user.Username, &l.user.Role)
	if err == nil {
		l.page, err = m.find(r.Context(), l.user, page)
	}
	if err != nil || !l.page.Shared {
		m.misses.add(from, 1)
		platform.Error(w, 404, "This link expired or was removed")
		return l, false
	}
	return l, true
}

func (l wallLink) hide(t *Tile) {
	t.MonitorID = ""
	if !l.addresses || strings.HasPrefix(t.URL, "#") {
		t.URL = ""
	}
}

func (m *Module) wall(w http.ResponseWriter, r *http.Request) {
	l, ok := m.token(w, r)
	if !ok {
		return
	}
	d := l.page.Definition
	for g := range d.Groups {
		for i := range d.Groups[g].Tiles {
			l.hide(&d.Groups[g].Tiles[i])
		}
	}
	platform.JSON(w, 200, WallPage{l.page.Name, d, l.page.Version, l.expires})
}

func (m *Module) wallLive(w http.ResponseWriter, r *http.Request) {
	l, ok := m.token(w, r)
	if !ok {
		return
	}
	m.cacheMu.Lock()
	c, hit := m.cache[l.id]
	m.cacheMu.Unlock()
	if !hit || time.Since(c.at) > wallFresh || c.live.Version != l.page.Version {
		// Only the person's rights are carried over, nothing of the request.
		c = cached{time.Now(), m.see(r.Context(), l.page, m.as(r.Context(), l.user))}
		for i := range c.live.Auto {
			l.hide(&c.live.Auto[i])
		}
		m.cacheMu.Lock()
		if len(m.cache) > 500 {
			clear(m.cache)
		}
		m.cache[l.id] = c
		m.cacheMu.Unlock()
		_, _ = m.DB.Exec(r.Context(), `UPDATE start_links SET seen_at=now() WHERE id::text=$1 AND (seen_at IS NULL OR seen_at<now()-interval '1 minute')`, l.id)
	}
	platform.JSON(w, 200, c.live)
}
