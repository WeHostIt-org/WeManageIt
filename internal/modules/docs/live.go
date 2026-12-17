package docs

import (
	"bytes"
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
}

// LiveInput asks for blocks.
type LiveInput struct {
	Blocks []LiveRef `json:"blocks"`
}

// LiveRunInput runs a block's item: the version is the one the reader
// confirmed, and confirm must be true.
type LiveRunInput struct {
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

// liveBlocks reads the live blocks of a page's Markdown, in order: fenced
// blocks whose info string is live, holding "<kind> <ref>".
func liveBlocks(body string) []LiveRef {
	var out []LiveRef
	lines := strings.Split(body, "\n")
	for i := 0; i < len(lines); i++ {
		l := strings.TrimRight(lines[i], "\r")
		t := strings.TrimLeft(l, " ")
		if len(l)-len(t) > 3 {
			continue
		}
		fence := ""
		switch {
		case strings.HasPrefix(t, "```"):
			fence = t[:strings.IndexFunc(t+"x", func(r rune) bool { return r != '`' })]
		case strings.HasPrefix(t, "~~~"):
			fence = t[:strings.IndexFunc(t+"x", func(r rune) bool { return r != '~' })]
		default:
			continue
		}
		info := strings.ToLower(strings.TrimSpace(t[len(fence):]))
		var inner []string
		j := i + 1
		for ; j < len(lines); j++ {
			c := strings.TrimSpace(strings.TrimRight(lines[j], "\r"))
			if strings.HasPrefix(c, fence) && strings.Trim(c, fence[:1]) == "" {
				break
			}
			inner = append(inner, c)
		}
		i = j
		if info != "live" {
			continue
		}
		ref := LiveRef{}
		for _, c := range inner {
			if c == "" {
				continue
			}
			f := strings.Fields(c)
			if len(f) == 2 {
				ref = LiveRef{Kind: strings.ToLower(f[0]), Ref: f[1]}
			}
			break
		}
		out = append(out, ref)
	}
	return out
}

// checkLiveBlocks refuses a page with more live blocks than a page may
// hold, or one naming a kind or reference that cannot be.
func checkLiveBlocks(body string) error {
	if !strings.Contains(body, "live") {
		return nil
	}
	blocks := liveBlocks(body)
	if len(blocks) > maxLiveBlocks {
		return refuse(400, fmt.Sprintf("A page holds at most %d live blocks", maxLiveBlocks))
	}
	for _, b := range blocks {
		if liveKinds[b.Kind] == "" || !liveRefPattern.MatchString(b.Ref) {
			return refuse(400, "A live block is a kind (asset, monitor, slo, runbook, action, flow or recovery-plan) and an ID, such as: runbook 6f1c0d7e-…")
		}
	}
	return nil
}

// liveCache keeps resolved cards per reader for liveTTL.
type liveCache struct {
	mu      sync.Mutex
	entries map[string]liveEntry
}

type liveEntry struct {
	card    LiveCard
	expires time.Time
}

var cards = &liveCache{entries: map[string]liveEntry{}}

func (c *liveCache) get(key string, now time.Time) (LiveCard, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || now.After(e.expires) {
		return LiveCard{}, false
	}
	return e.card, true
}

func (c *liveCache) put(key string, card LiveCard, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxLiveCache {
		for k, e := range c.entries {
			if now.After(e.expires) {
				delete(c.entries, k)
			}
		}
		// Still full: start again rather than grow.
		if len(c.entries) >= maxLiveCache {
			c.entries = map[string]liveEntry{}
		}
	}
	c.entries[key] = liveEntry{card, now.Add(liveTTL)}
}

// live resolves blocks for the caller.
func (m *Module) live(w http.ResponseWriter, r *http.Request) {
	if m.API == nil {
		platform.Error(w, 503, "Live blocks are not available")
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
	if c, ok := cards.get(key, now); ok {
		return c
	}
	c, err := m.resolveCard(ctx, r, b)
	if err != nil {
		c = none
	}
	c.Kind, c.Ref = b.Kind, b.Ref
	cards.put(key, c, now)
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
		if it.Version > 0 {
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
			ID, Name, Description string
			Target                float64
			WindowDays            int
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
		c.Title, c.Status = text(s.Name), status
		c.Facts = facts("About", s.Description, "Target", target, "Window", window, "Achieved", percent(rep.Achieved), "Error Budget Left", percent(rep.BudgetRemaining))
		c.Link = "#SLOs"
	default:
		return c, errLive
	}
	if c.Title == "" {
		return c, errLive
	}
	return c, nil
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
		path, body = "/api/runbooks/"+id+"/runs", map[string]any{}
	case "action":
		path, body = "/api/actions/"+id+"/run", map[string]any{"version": in.Version, "source": "docs"}
	case "flow":
		path, body = "/api/flows/"+id+"/run", map[string]any{"version": in.Version}
	}
	code, out, err := m.call(r.Context(), r, "POST", path, body)
	if err != nil {
		platform.Error(w, 502, "The run could not be started")
		return
	}
	platform.Audit(m.DB, r, "docs.live.run", in.Kind+":"+in.Ref, map[bool]string{true: "success", false: "failure"}[code < 300])
	if !json.Valid(out) {
		out = []byte("null")
	}
	platform.JSON(w, 200, LiveRunResult{Status: code, Result: out})
}
