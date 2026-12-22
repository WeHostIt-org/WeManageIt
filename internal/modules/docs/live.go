package docs

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
)

// Live blocks (DW3) put platform data on a page: an Inventory asset, an
// uptime check with its response times, an Observe SLO, a Runbook, an Action, a Flow or a
// recovery plan. A page holds only the block's kind and the item's ID, as
// a fenced block:
//
//	```live
//	runbook 6f1c0d7e-…
//	```
//
// What the block shows is never stored: each reader's browser asks for the
// page's blocks (POST /api/docs/live), and Core reads each item through its
// own API as that reader, with their rights, the way MCP and dashboards
// call it, and keeps only the few fields listed for the kind. So a page
// shows each reader only what they could open themselves, nothing a block
// resolves reaches the page's text, its versions, search or exports, and no
// secret (a check's push token or saved spec, a script's inputs) is ever
// read into a block. A block the reader may not see, that does not exist or
// that could not be read answers the same: not available.
//
// Work is bounded: at most maxLiveBlocks blocks a page and a request, each
// read with a time limit and at most maxLiveBody bytes, a few at a time,
// and answers are kept for liveTTL per reader (never shared between
// readers).
//
// Running something from a page (POST /api/docs/live/run) goes through the
// item's own run endpoint as the reader, so its rights, Approvals, change
// calendar and one-run-at-a-time rules apply unchanged. The request names
// the version the reader confirmed, and the run is refused when the item
// changed since, so neither an edited page nor an edited item can change
// what the person agreed to; a page never supplies inputs.
//
// Public sites (DW5) never show live blocks: LivePublic says which kinds
// may appear there, and none may.

const (
	maxLiveBlocks = 20
	maxLiveBody   = 1 << 20
	liveTTL       = 30 * time.Second
	liveTimeout   = 5 * time.Second
	liveParallel  = 4
	maxLiveCache  = 5000
	maxLiveText   = 200
	maxLivePoints = 60
	// maxLiveReadme bounds an IaC project's README in its block.
	maxLiveReadme = 16 << 10
)

// liveKinds are the kinds of live block, with the words the app shows.
var liveKinds = map[string]string{
	"asset":         "Inventory Asset",
	"monitor":       "Uptime Check",
	"runbook":       "Runbook",
	"action":        "Action",
	"flow":          "Flow",
	"recovery-plan": "Recovery Plan",
	"slo":           "SLO",
	"iac-project":   "IaC Project",
}

// liveRuns are the kinds a reader may run from a page.
var liveRuns = map[string]bool{"runbook": true, "action": true, "flow": true}

// LivePublic says whether a kind of live block may appear on a public site.
// None may: each shows data about the platform that only signed-in people
// with rights to it may see, and a public reader has none.
func LivePublic(kind string) bool { return false }

var liveRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]{0,127}$`)

// LiveRef names one live block.
type LiveRef struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}

// LiveFact is a label and its value, both text.
type LiveFact struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// LiveRun is what running the block's item means, when the reader may.
type LiveRun struct {
	Label   string `json:"label"`
	Version int    `json:"version"`
}

// LiveCard is a block as one reader sees it. Available false is the only
// answer for an item that is hidden from them, missing or failed to read.
type LiveCard struct {
	Kind      string     `json:"kind"`
	Ref       string     `json:"ref"`
	Available bool       `json:"available"`
	Title     string     `json:"title,omitempty"`
	Status    string     `json:"status,omitempty"`
	Facts     []LiveFact `json:"facts,omitempty"`
	// Points are response times in milliseconds, oldest first (checks).
	Points []float64 `json:"points,omitempty"`
	Run    *LiveRun  `json:"run,omitempty"`
	// Link opens the item in the app.
	Link string `json:"link,omitempty"`
	// Text is longer plain text shown as it is (an IaC project's README).
	Text string `json:"text,omitempty"`
}

// LiveInput asks for blocks.
type LiveInput struct {
	Blocks []LiveRef `json:"blocks"`
}

// LiveRunInput runs a block's item from a page: the page must hold the
// block, the version is the one the reader confirmed, and confirm must be
// true.
type LiveRunInput struct {
	Page    string `json:"page"`
	Kind    string `json:"kind"`
	Ref     string `json:"ref"`
	Version int    `json:"version"`
	Confirm bool   `json:"confirm"`
}

// LiveRunResult is what the item's run endpoint answered.
type LiveRunResult struct {
	Status int             `json:"status"`
	Result json.RawMessage `json:"result"`
}

// What is a live block is decided here and, in the app, by
// web/src/modules/docs/model.ts (liveBlocksOf), the same way: both are
// tested against web/src/modules/docs/live-blocks.json.
//
// A live block is a fenced block that opens at the start of a line (not
// indented, not in a quote or list) with ``` or ~~~ and the info string
// live, alone, and whose text is one line, "<kind> <id>", with a known kind
// and a valid ID, then only blank lines. Anything else, such as a code
// sample written in a language called live, is an ordinary code block:
// pages are never refused for it.

// liveBlockOf decides whether a fenced block with this info string and
// text is a live block, and which.
func liveBlockOf(info, text string) (LiveRef, bool) {
	if strings.TrimSpace(info) != "live" {
		return LiveRef{}, false
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	f := strings.Fields(lines[0])
	if len(f) != 2 || liveKinds[f[0]] == "" || !liveRefPattern.MatchString(f[1]) {
		return LiveRef{}, false
	}
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) != "" {
			return LiveRef{}, false
		}
	}
	return LiveRef{Kind: f[0], Ref: f[1]}, true
}

// liveBlocks reads the live blocks of a page's Markdown, in order, each
// time it appears.
func liveBlocks(body string) []LiveRef {
	var out []LiveRef
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		var c byte
		switch {
		case strings.HasPrefix(l, "```"):
			c = '`'
		case strings.HasPrefix(l, "~~~"):
			c = '~'
		default:
			continue
		}
		n := 0
		for n < len(l) && l[n] == c {
			n++
		}
		info := l[n:]
		if c == '`' && strings.Contains(info, "`") {
			// Not a fence (CommonMark): an info string never holds a backtick.
			continue
		}
		var inner []string
		j := i + 1
		for ; j < len(lines); j++ {
			if closesFence(lines[j], c, n) {
				break
			}
			inner = append(inner, lines[j])
		}
		i = j
		if ref, ok := liveBlockOf(info, strings.Join(inner, "\n")); ok {
			out = append(out, ref)
		}
	}
	return out
}

// closesFence reports whether line closes a fence of n characters c: at
// most three spaces, at least n of c, then only spaces.
func closesFence(line string, c byte, n int) bool {
	t := strings.TrimLeft(line, " ")
	if len(line)-len(t) > 3 {
		return false
	}
	k := 0
	for k < len(t) && t[k] == c {
		k++
	}
	return k >= n && strings.TrimRight(t[k:], " \t") == ""
}

// Per person (tenant and account): at most liveRequests block requests and
// liveRunRequests runs a minute, and at most livePerPerson cached cards.
const (
	liveRequests    = 60
	liveRunRequests = 10
	livePerPerson   = 200
)

// liveCache keeps resolved cards per reader for liveTTL: at most
// livePerPerson for one person and maxLiveCache in all, the oldest going
// first when either is full.
type liveCache struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	order   *list.List // of *liveEntry, oldest first
	people  map[string]*list.List
}

type liveEntry struct {
	key, person string
	card        LiveCard
	expires     time.Time
	mine        *list.Element // in people[person]
}

func newLiveCache() *liveCache {
	return &liveCache{entries: map[string]*list.Element{}, order: list.New(), people: map[string]*list.List{}}
}

var cards = newLiveCache()

func (c *liveCache) get(key string, now time.Time) (LiveCard, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return LiveCard{}, false
	}
	e := el.Value.(*liveEntry)
	if now.After(e.expires) {
		c.drop(el)
		return LiveCard{}, false
	}
	return e.card, true
}

// drop removes an entry; the caller holds mu.
func (c *liveCache) drop(el *list.Element) {
	e := el.Value.(*liveEntry)
	c.order.Remove(el)
	delete(c.entries, e.key)
	if mine := c.people[e.person]; mine != nil {
		mine.Remove(e.mine)
		if mine.Len() == 0 {
			delete(c.people, e.person)
		}
	}
}

func (c *liveCache) put(person, key string, card LiveCard, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		c.drop(el)
	}
	for {
		mine := c.people[person]
		if mine == nil || mine.Len() < livePerPerson {
			break
		}
		c.drop(mine.Front().Value.(*list.Element))
	}
	for c.order.Len() >= maxLiveCache {
		c.drop(c.order.Front())
	}
	mine := c.people[person]
	if mine == nil {
		mine = list.New()
		c.people[person] = mine
	}
	e := &liveEntry{key: key, person: person, card: card, expires: now.Add(liveTTL)}
	el := c.order.PushBack(e)
	e.mine = mine.PushBack(el)
	c.entries[key] = el
}

// size is how many cards are kept, in all and for person (tests).
func (c *liveCache) size(person string) (int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	if mine := c.people[person]; mine != nil {
		n = mine.Len()
	}
	return c.order.Len(), n
}

// liveLimiter counts a person's requests a minute.
type liveLimiter struct {
	mu      sync.Mutex
	windows map[string]*liveWindow
}

type liveWindow struct {
	start time.Time
	n     int
}

var liveLimits = &liveLimiter{windows: map[string]*liveWindow{}}

// allow counts one request of key and reports whether it is within limit
// a minute.
func (l *liveLimiter) allow(key string, limit int, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.windows) > 10000 {
		for k, w := range l.windows {
			if now.Sub(w.start) > time.Minute {
				delete(l.windows, k)
			}
		}
	}
	w := l.windows[key]
	if w == nil || now.Sub(w.start) > time.Minute {
		w = &liveWindow{start: now}
		l.windows[key] = w
	}
	w.n++
	return w.n <= limit
}

// liveOwner is who the limits and the cache count a request against.
func liveOwner(ctx context.Context, r *http.Request) string {
	return fmt.Sprintf("%d|%s", tenantOf(ctx), platform.CurrentUser(r).ID)
}

// cacheable reports whether cards resolved for r may be kept: only for a
// browser session acting with its own access. A request with a key (scoped
// or not) or a run's token, or one capped by a run's authors, reads fresh
// each time, so a narrower credential never sees what a wider one read.
func cacheable(r *http.Request) bool {
	return r.Header.Get("Authorization") == "" && len(platform.ScopesFrom(r.Context())) == 0 && len(platform.RunCapsFrom(r.Context())) == 0
}

// live resolves blocks for the caller.
func (m *Module) live(w http.ResponseWriter, r *http.Request) {
	if m.API == nil {
		platform.Error(w, 503, "Live blocks are not available")
		return
	}
	if !liveLimits.allow("live|"+liveOwner(r.Context(), r), liveRequests, m.now()) {
		platform.Error(w, 429, "Too many live block requests; wait a minute")
		return
	}
	var in LiveInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Blocks) > maxLiveBlocks {
		platform.Error(w, 400, fmt.Sprintf("Ask for at most %d live blocks", maxLiveBlocks))
		return
	}
	out := make([]LiveCard, len(in.Blocks))
	sem := make(chan struct{}, liveParallel)
	var wg sync.WaitGroup
	ctx, cancel := context.WithTimeout(r.Context(), 3*liveTimeout)
	defer cancel()
	for i, b := range in.Blocks {
		wg.Add(1)
		go func(i int, b LiveRef) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = m.card(ctx, r, b)
		}(i, b)
	}
	wg.Wait()
	platform.JSON(w, 200, out)
}

// card is one block as the caller sees it.
func (m *Module) card(ctx context.Context, r *http.Request, b LiveRef) LiveCard {
	none := LiveCard{Kind: b.Kind, Ref: b.Ref}
	if liveKinds[b.Kind] == "" || !liveRefPattern.MatchString(b.Ref) {
		return none
	}
	u := platform.CurrentUser(r)
	if u.ID == "" {
		return none
	}
	role := u.Role
	if d, ok := platform.DelegationFrom(ctx); ok {
		role = "delegated:" + d.Role
	}
	key := fmt.Sprintf("%d|%s|%s|%s|%s", tenantOf(ctx), u.ID, role, b.Kind, b.Ref)
	now := m.now()
	keep := cacheable(r)
	if keep {
		if c, ok := cards.get(key, now); ok {
			return c
		}
	}
	c, err := m.resolveCard(ctx, r, b)
	if err != nil {
		c = none
	}
	c.Kind, c.Ref = b.Kind, b.Ref
	if keep {
		cards.put(liveOwner(ctx, r), key, c, now)
	}
	return c
}

// errLive is any failure reading an item: the answer is not available.
var errLive = errors.New("not available")

// call calls Core's API as the reader, at most maxLiveBody bytes of answer.
func (m *Module) call(ctx context.Context, r *http.Request, method, path string, body any) (int, []byte, error) {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return 0, nil, err
		}
	}
	// The reader as themselves: a delegated session uses the delegated
	// role, as MCP does; a Flow run's identity never carries over.
	c := platform.WithoutFlowRun(ctx)
	u := platform.CurrentUser(r)
	if d, ok := platform.DelegationFrom(c); ok {
		u.Role = d.Role
		c = platform.WithUser(platform.WithoutDelegation(c), u)
	}
	c, cancel := context.WithTimeout(c, liveTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(c, method, "http://core"+path, &buf)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	rec := &cappedWriter{header: http.Header{}, code: 200}
	m.API.ServeHTTP(rec, req)
	if rec.over {
		return 0, nil, errLive
	}
	return rec.code, rec.body.Bytes(), nil
}

// cappedWriter keeps at most maxLiveBody bytes of an answer.
type cappedWriter struct {
	header http.Header
	code   int
	body   bytes.Buffer
	over   bool
}

func (c *cappedWriter) Header() http.Header  { return c.header }
func (c *cappedWriter) WriteHeader(code int) { c.code = code }
func (c *cappedWriter) Write(p []byte) (int, error) {
	if c.body.Len()+len(p) > maxLiveBody {
		c.over = true
		return 0, errLive
	}
	return c.body.Write(p)
}

// read GETs a path as the reader into v.
func (m *Module) read(ctx context.Context, r *http.Request, path string, v any) error {
	code, body, err := m.call(ctx, r, "GET", path, nil)
	if err != nil || code != 200 {
		return errLive
	}
	if json.Unmarshal(body, v) != nil {
		return errLive
	}
	return nil
}

// text keeps a value as at most maxLiveText characters of one line.
func text(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxLiveText {
		s = string(r[:maxLiveText-1]) + "…"
	}
	return s
}

func facts(pairs ...string) []LiveFact {
	var out []LiveFact
	for i := 0; i+1 < len(pairs); i += 2 {
		if v := text(pairs[i+1]); v != "" {
			out = append(out, LiveFact{Label: pairs[i], Value: v})
		}
	}
	return out
}

func percent(f *float64) string {
	if f == nil {
		return ""
	}
	return strconv.FormatFloat(math.Round(*f*10000)/100, 'f', -1, 64) + "%"
}

func words(s string) string {
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "_", " ")
	return strings.ToUpper(s[:1]) + s[1:]
}

// resolveCard reads the item of a block as the reader, keeping only the
// fields listed here.
func (m *Module) resolveCard(ctx context.Context, r *http.Request, b LiveRef) (LiveCard, error) {
	id := url.PathEscape(b.Ref)
	c := LiveCard{Available: true}
	switch b.Kind {
	case "asset":
		var a struct {
			ID, Kind, Name, State, Health, Location, Stage string
			Owner                                          *struct{ Name string }
		}
		if err := m.read(ctx, r, "/api/inventory/assets/"+id, &a); err != nil {
			return c, err
		}
		owner := ""
		if a.Owner != nil {
			owner = a.Owner.Name
		}
		c.Title, c.Status = text(a.Name), words(a.Health)
		c.Facts = facts("Kind", words(a.Kind), "State", words(a.State), "Location", a.Location, "Stage", words(a.Stage), "Owner", owner)
		c.Link = "#inventory/asset/" + url.PathEscape(a.ID)
	case "monitor":
		var mon struct {
			ID, Name, Type string
			Active         bool
			State          struct {
				Status    string
				LatencyMs *int
				Uptime24h *float64
				Uptime30d *float64
			}
		}
		if err := m.read(ctx, r, "/api/uptime/monitors/"+id, &mon); err != nil {
			return c, err
		}
		var hist struct {
			Buckets []struct{ Avg *float64 }
		}
		if m.read(ctx, r, "/api/uptime/monitors/"+id+"/stats?range=24h", &hist) == nil {
			step := max(1, len(hist.Buckets)/maxLivePoints)
			for i := 0; i < len(hist.Buckets) && len(c.Points) < maxLivePoints; i += step {
				v := 0.0
				if a := hist.Buckets[i].Avg; a != nil {
					v = math.Round(*a)
				}
				c.Points = append(c.Points, v)
			}
		}
		status := words(mon.State.Status)
		if !mon.Active {
			status = "Paused"
		}
		latency := ""
		if mon.State.LatencyMs != nil {
			latency = strconv.Itoa(*mon.State.LatencyMs) + " ms"
		}
		c.Title, c.Status = text(mon.Name), status
		c.Facts = facts("Type", strings.ToUpper(mon.Type), "Response Time", latency, "Uptime (24 Hours)", percent(mon.State.Uptime24h), "Uptime (30 Days)", percent(mon.State.Uptime30d))
		c.Link = "#monitor/" + url.PathEscape(mon.ID)
	case "runbook":
		var rb struct {
			ID, Name, Description string
			Published, OpenRuns   int
			Can                   []string
		}
		if err := m.read(ctx, r, "/api/runbooks/"+id, &rb); err != nil {
			return c, err
		}
		c.Title = text(rb.Name)
		c.Facts = facts("About", rb.Description, "Published Version", versionText(rb.Published), "Open Runs", strconv.Itoa(rb.OpenRuns))
		if rb.Published == 0 {
			c.Status = "Not Published"
		}
		for _, can := range rb.Can {
			if can == "run" && rb.Published > 0 {
				c.Run = &LiveRun{Label: "Start Run", Version: rb.Published}
			}
		}
		c.Link = "#runbook/" + url.PathEscape(rb.ID) + "/steps"
	case "action", "flow":
		var it struct {
			ID, Name, Description, WorkspaceID string
			Version                            int
		}
		path := "/api/actions/"
		if b.Kind == "flow" {
			path = "/api/flows/"
		}
		if err := m.read(ctx, r, path+id, &it); err != nil {
			return c, err
		}
		c.Title = text(it.Name)
		c.Facts = facts("About", it.Description, "Version", versionText(it.Version))
		// Run is offered only to people who may run it.
		if it.Version > 0 && m.mayCall(r, "POST", path+id+"/run") {
			c.Run = &LiveRun{Label: "Run " + liveKinds[b.Kind], Version: it.Version}
		}
		if b.Kind == "flow" {
			c.Link = "#Flows?flow=" + url.QueryEscape(it.ID)
		} else {
			c.Link = "#Actions?workspace=" + url.QueryEscape(it.WorkspaceID) + "&script=" + url.QueryEscape(it.ID)
		}
	case "recovery-plan":
		var p struct {
			ID, Name, Description string
			PublishedVersion      int
			Archived              bool
			Draft                 struct {
				Steps []json.RawMessage
			}
		}
		if err := m.read(ctx, r, "/api/recovery/plans/"+id, &p); err != nil {
			return c, err
		}
		status := "Published"
		switch {
		case p.Archived:
			status = "Archived"
		case p.PublishedVersion == 0:
			status = "Not Published"
		}
		c.Title, c.Status = text(p.Name), status
		c.Facts = facts("About", p.Description, "Published Version", versionText(p.PublishedVersion), "Steps", strconv.Itoa(len(p.Draft.Steps)))
		c.Link = "#Recovery%20plans?plan=" + url.QueryEscape(p.ID)
	case "slo":
		var s struct {
			ID, Name, Description, Window string
			Target                        float64
			WindowDays                    int
		}
		if err := m.read(ctx, r, "/api/observe/slos/"+id, &s); err != nil {
			return c, err
		}
		var rep struct {
			Achieved, BudgetRemaining *float64
		}
		status := ""
		if m.read(ctx, r, "/api/observe/slos/"+id+"/report", &rep) == nil && rep.Achieved != nil {
			status = "Met"
			if *rep.Achieved < s.Target {
				status = "Not Met"
			}
		}
		target := percent(&s.Target)
		window := ""
		if s.WindowDays > 0 {
			window = strconv.Itoa(s.WindowDays) + " days"
		}
		if s.Window == "calendar-month" {
			window = "Calendar month"
		}
		c.Title, c.Status = text(s.Name), status
		c.Facts = facts("About", s.Description, "Target", target, "Window", window, "Achieved", percent(rep.Achieved), "Error Budget Left", percent(rep.BudgetRemaining))
		c.Link = "#observe/slos?slo=" + url.QueryEscape(s.ID)
	case "iac-project":
		var p struct {
			ID, Name, Branch, Path string
			Environments           []struct{ Name string }
			LastRun                *struct{ State string }
		}
		if err := m.read(ctx, r, "/api/iac/projects/"+id, &p); err != nil {
			return c, err
		}
		var rd struct{ Text, Commit string }
		_ = m.read(ctx, r, "/api/iac/projects/"+id+"/readme", &rd)
		envs := make([]string, 0, len(p.Environments))
		for _, e := range p.Environments {
			envs = append(envs, e.Name)
		}
		status := "No Runs Yet"
		if p.LastRun != nil {
			status = words(p.LastRun.State)
		}
		commit := rd.Commit
		if len(commit) > 12 {
			commit = commit[:12]
		}
		c.Title, c.Status = text(p.Name), status
		c.Facts = facts("Branch", p.Branch, "Folder", p.Path, "Environments", strings.Join(envs, ", "), "README From Commit", commit)
		// The README as text, never rendered: it is repository content.
		c.Text = rd.Text
		if len(c.Text) > maxLiveReadme {
			c.Text = c.Text[:maxLiveReadme]
		}
		c.Link = "#IaC%20projects?project=" + url.QueryEscape(p.ID)
	default:
		return c, errLive
	}
	if c.Title == "" {
		return c, errLive
	}
	return c, nil
}

// mayCall reports whether the reader may call method and path; without the
// check (tests), administrators only.
func (m *Module) mayCall(r *http.Request, method, path string) bool {
	if m.Can == nil {
		return platform.CurrentUser(r).Role == "admin"
	}
	return m.Can(r, method, path)
}

func versionText(v int) string {
	if v <= 0 {
		return ""
	}
	return strconv.Itoa(v)
}

// runLive runs a block's item as the reader, once they confirmed it.
func (m *Module) runLive(w http.ResponseWriter, r *http.Request) {
	if m.API == nil {
		platform.Error(w, 503, "Live blocks are not available")
		return
	}
	var in LiveRunInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !in.Confirm {
		platform.Error(w, 400, "Confirm the run first")
		return
	}
	if !liveRuns[in.Kind] || !liveRefPattern.MatchString(in.Ref) || in.Version <= 0 {
		platform.Error(w, 400, "Only Runbooks, Actions and Flows run from a page")
		return
	}
	if !liveLimits.allow("run|"+liveOwner(r.Context(), r), liveRunRequests, m.now()) {
		platform.Error(w, 429, "Too many runs started from pages; wait a minute")
		return
	}
	// The run starts from a page the reader may read, which holds the
	// block: its source names the page.
	_, page, err := m.pageWorld(r.Context(), m.viewer(r), in.Page, View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	held := false
	for _, b := range liveBlocks(page.Body) {
		held = held || (b.Kind == in.Kind && b.Ref == in.Ref)
	}
	if !held {
		platform.Error(w, 404, "The page has no such live block; reload it")
		return
	}
	// What the reader confirmed is read again, as them: a changed item (or
	// one they may no longer run) is refused rather than run.
	c, err := m.resolveCard(r.Context(), r, LiveRef{Kind: in.Kind, Ref: in.Ref})
	if err != nil || c.Run == nil {
		platform.Error(w, 404, "Not available")
		return
	}
	if c.Run.Version != in.Version {
		platform.Error(w, 409, "It changed since you confirmed; review it and run again")
		return
	}
	id := url.PathEscape(in.Ref)
	var path string
	var body any
	switch in.Kind {
	case "runbook":
		path, body = "/api/runbooks/"+id+"/runs", map[string]any{"version": in.Version}
	case "action":
		path, body = "/api/actions/"+id+"/run", map[string]any{"version": in.Version, "source": "docs:" + page.ID}
	case "flow":
		path, body = "/api/flows/"+id+"/run", map[string]any{"version": in.Version}
	}
	code, out, err := m.call(r.Context(), r, "POST", path, body)
	if err != nil {
		platform.Error(w, 502, "The run could not be started")
		return
	}
	platform.Audit(m.DB, r, "docs.live.run", in.Kind+":"+in.Ref+" page:"+page.ID, map[bool]string{true: "success", false: "failure"}[code < 300])
	if !json.Valid(out) {
		out = []byte("null")
	}
	// A step-up the run needs is asked for in the page, as for any request:
	// the answer is passed on, and the browser retries with the proof.
	var asks struct {
		StepUp bool `json:"stepUp"`
	}
	if code == 403 && json.Unmarshal(out, &asks) == nil && asks.StepUp {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(403)
		_, _ = w.Write(out)
		return
	}
	platform.JSON(w, 200, LiveRunResult{Status: code, Result: out})
}
