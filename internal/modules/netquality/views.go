package netquality

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/netmesh"
	"wemanageit/internal/platform"
)

// Link is one direction between two servers, or a server and a target.
type Link struct {
	ID       string `json:"id"`
	GroupID  string `json:"groupId"`
	Group    string `json:"group"`
	SourceID string `json:"sourceId"`
	Source   string `json:"source"`
	// TargetID is empty for an external target.
	TargetID string `json:"targetId"`
	Target   string `json:"target"`
	Address  string `json:"address"`
	Method   string `json:"method"`
	Port     int    `json:"port"`
	// IntervalSeconds and Count are what the source runs, which its packet
	// limit may have slowed.
	IntervalSeconds int `json:"intervalSeconds"`
	Count           int `json:"count"`
	// State is ok, degraded, down (it answered before), unreachable (it
	// never did) or unknown (not measured); Since is when it began.
	State string    `json:"state"`
	Since time.Time `json:"since"`
	// Problem says why Core does not have it measured, Error why the
	// server's last attempt could not measure.
	Problem string     `json:"problem"`
	Error   string     `json:"error"`
	LastAt  *time.Time `json:"lastAt"`
	// The latest round (milliseconds; null without an answer) and the loss
	// percent of the last ten.
	P50Ms    *float64 `json:"p50Ms"`
	P95Ms    *float64 `json:"p95Ms"`
	JitterMs *float64 `json:"jitterMs"`
	Loss     *float64 `json:"loss"`
	// ReverseID is the link back; OneWay says only one of the two
	// directions answers.
	ReverseID    string `json:"reverseId"`
	ReverseState string `json:"reverseState"`
	OneWay       bool   `json:"oneWay"`
}

const linkColumns = `SELECT l.id::text,g.id::text,g.name,s.id::text,s.name,COALESCE(t.id::text,''),COALESCE(t.name,l.target_name),l.address,l.method,l.port,l.interval_s,l.count,l.state,l.since,
 l.problem,l.error,l.last_at,l.recent,COALESCE(r.id::text,''),COALESCE(r.state,'')
 FROM netmesh_links l JOIN netmesh_groups g ON g.id=l.group_id JOIN environments s ON s.id=l.source LEFT JOIN environments t ON t.id=l.target
 LEFT JOIN netmesh_links r ON r.group_id=l.group_id AND r.source=l.target AND r.target=l.source AND r.active WHERE l.active AND g.enabled `

func ms(us int) *float64 { v := float64(us) / 1000; return &v }

func (m *Module) links(ctx context.Context, where string, args ...any) ([]Link, error) {
	rows, err := m.DB.Query(ctx, linkColumns+where+` ORDER BY lower(g.name),lower(s.name),lower(COALESCE(t.name,l.target_name)),l.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Link{}
	for rows.Next() {
		var l Link
		var raw []byte
		if err := rows.Scan(&l.ID, &l.GroupID, &l.Group, &l.SourceID, &l.Source, &l.TargetID, &l.Target, &l.Address, &l.Method, &l.Port, &l.IntervalSeconds, &l.Count, &l.State, &l.Since,
			&l.Problem, &l.Error, &l.LastAt, &raw, &l.ReverseID, &l.ReverseState); err != nil {
			return nil, err
		}
		var recent []moment
		if json.Unmarshal(raw, &recent) == nil && len(recent) > 0 {
			loss := lossOf(recent)
			l.Loss = &loss
			if last := recent[len(recent)-1]; last.Received > 0 {
				l.P50Ms, l.P95Ms, l.JitterMs = ms(last.P50), ms(last.P95), ms(last.Jitter)
			}
		}
		silent := func(s string) bool { return s == Down || s == Unreachable }
		answers := func(s string) bool { return s == OK || s == Degraded }
		l.OneWay = (silent(l.State) && answers(l.ReverseState)) || (answers(l.State) && silent(l.ReverseState))
		out = append(out, l)
	}
	return out, rows.Err()
}

// visibleLinks are the links whose servers, both, the person reaches.
func (m *Module) visibleLinks(r *http.Request, where string, args ...any) ([]Link, error) {
	list, err := m.links(r.Context(), where, args...)
	if err != nil {
		return nil, err
	}
	reach := platform.Reaching(r, "read")
	if platform.Everything(reach) {
		return list, nil
	}
	return slices.DeleteFunc(list, func(l Link) bool {
		return !reach("server", l.SourceID) || (l.TargetID != "" && !reach("server", l.TargetID))
	}), nil
}

func (m *Module) listLinks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := m.visibleLinks(r, `AND ($1='' OR g.id::text=$1) AND ($2='' OR l.state=$2) AND ($3='' OR s.id::text=$3 OR t.id::text=$3)`, q.Get("group"), q.Get("state"), q.Get("server"))
	if err != nil {
		platform.Error(w, 500, "Could not load the links")
		return
	}
	platform.JSON(w, 200, list)
}

// readable loads the request's link, answering 404 when it is not there or
// the person does not reach both its servers.
func (m *Module) readable(w http.ResponseWriter, r *http.Request) (Link, bool) {
	list, err := m.visibleLinks(r, `AND l.id::text=$1`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load the link")
		return Link{}, false
	}
	if len(list) == 0 {
		platform.Error(w, 404, "Link not found")
		return Link{}, false
	}
	return list[0], true
}

func (m *Module) getLink(w http.ResponseWriter, r *http.Request) {
	if l, ok := m.readable(w, r); ok {
		platform.JSON(w, 200, l)
	}
}

// Stats sum a link up over a time. Times are milliseconds, null when
// nothing answered; percentiles over several rounds are averages of the
// rounds' own, weighted by answers.
type Stats struct {
	Sent     int      `json:"sent"`
	Received int      `json:"received"`
	Loss     *float64 `json:"loss"`
	MinMs    *float64 `json:"minMs"`
	P50Ms    *float64 `json:"p50Ms"`
	P95Ms    *float64 `json:"p95Ms"`
	MaxMs    *float64 `json:"maxMs"`
	JitterMs *float64 `json:"jitterMs"`
}

// Point is a link's Stats from At for the history's step.
type Point struct {
	At time.Time `json:"at"`
	Stats
}

// History is a link over a time, and the same length before it when asked.
type History struct {
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
	StepSeconds int       `json:"stepSeconds"`
	Points      []Point   `json:"points"`
	Summary     Stats     `json:"summary"`
	Previous    []Point   `json:"previous"`
	Before      *Stats    `json:"before"`
}

// sums are the columns Stats is read from, over minutes or hours.
const sums = `sum(sent)::int,sum(received)::int,COALESCE(min(min_us) FILTER (WHERE received>0),0)::int,(sum(p50_us::bigint*received)/GREATEST(sum(received),1))::int,
 (sum(p95_us::bigint*received)/GREATEST(sum(received),1))::int,max(max_us)::int,(sum(jitter_us::bigint*received)/GREATEST(sum(received),1))::int`

func stats(sent, received, low, p50, p95, high, jitter int) Stats {
	s := Stats{Sent: sent, Received: received}
	if sent > 0 {
		loss := 100 * float64(sent-received) / float64(sent)
		s.Loss = &loss
	}
	if received > 0 {
		s.MinMs, s.P50Ms, s.P95Ms, s.MaxMs, s.JitterMs = ms(low), ms(p50), ms(p95), ms(high), ms(jitter)
	}
	return s
}

// table is where a time from from is kept: minutes while they last and the
// span is short, else hours.
func (m *Module) table(from time.Time, span time.Duration, s Settings) (string, time.Duration) {
	if span <= 48*time.Hour && from.After(m.now().Add(-time.Duration(s.RawDays)*24*time.Hour)) {
		return "netmesh_minutes", time.Minute
	}
	return "netmesh_hours", time.Hour
}

func (m *Module) points(ctx context.Context, table, id string, from, to time.Time, step time.Duration) ([]Point, error) {
	rows, err := m.DB.Query(ctx, `SELECT to_timestamp(floor(extract(epoch FROM at)/$4)*$4) AS bucket,`+sums+` FROM `+table+` WHERE link_id=$1 AND at>=$2 AND at<$3 GROUP BY 1 ORDER BY 1`,
		id, from, to, step.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Point{}
	for rows.Next() {
		var at time.Time
		var a, b, c, d, e, f, g int
		if err := rows.Scan(&at, &a, &b, &c, &d, &e, &f, &g); err != nil {
			return nil, err
		}
		out = append(out, Point{At: at.UTC(), Stats: stats(a, b, c, d, e, f, g)})
	}
	return out, rows.Err()
}

func (m *Module) summary(ctx context.Context, table, id string, from, to time.Time) (Stats, error) {
	var a, b, c, d, e, f, g *int
	if err := m.DB.QueryRow(ctx, `SELECT `+sums+` FROM `+table+` WHERE link_id=$1 AND at>=$2 AND at<$3`, id, from, to).Scan(&a, &b, &c, &d, &e, &f, &g); err != nil {
		return Stats{}, err
	}
	v := func(p *int) int { return orPtr(p, 0) }
	return stats(v(a), v(b), v(c), v(d), v(e), v(f), v(g)), nil
}

func (m *Module) linkHistory(w http.ResponseWriter, r *http.Request) {
	l, ok := m.readable(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	to, from := m.now().UTC(), time.Time{}
	var err error
	if s := q.Get("to"); s != "" {
		if to, err = time.Parse(time.RFC3339, s); err != nil {
			platform.Error(w, 400, "Give from and to as RFC 3339 times")
			return
		}
	}
	from = to.Add(-6 * time.Hour)
	if s := q.Get("from"); s != "" {
		if from, err = time.Parse(time.RFC3339, s); err != nil {
			platform.Error(w, 400, "Give from and to as RFC 3339 times")
			return
		}
	}
	span := to.Sub(from)
	if span < time.Minute || span > 1100*24*time.Hour {
		platform.Error(w, 400, "Choose a time of 1 minute to 1100 days")
		return
	}
	compare := q.Get("compare") == "true"
	ctx := r.Context()
	settings, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not load the history")
		return
	}
	oldest := from
	if compare {
		oldest = from.Add(-span)
	}
	table, unit := m.table(oldest, span, settings)
	// Up to about 300 points.
	step := max((span/300).Truncate(unit)+unit, unit)
	if span <= 300*unit {
		step = unit
	}
	out := History{From: from, To: to, StepSeconds: int(step.Seconds()), Previous: []Point{}}
	if out.Points, err = m.points(ctx, table, l.ID, from, to, step); err == nil {
		out.Summary, err = m.summary(ctx, table, l.ID, from, to)
	}
	if err == nil && compare {
		var before Stats
		if out.Previous, err = m.points(ctx, table, l.ID, oldest, from, step); err == nil {
			before, err = m.summary(ctx, table, l.ID, oldest, from)
			out.Before = &before
		}
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the history")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) linkPaths(w http.ResponseWriter, r *http.Request) {
	l, ok := m.readable(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,reason,at,address,reached,hops,error FROM netmesh_paths WHERE link_id=$1 ORDER BY at DESC LIMIT 100`, l.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the paths")
		return
	}
	defer rows.Close()
	out := []Path{}
	for rows.Next() {
		var p Path
		var hops []byte
		if rows.Scan(&p.ID, &p.Reason, &p.At, &p.Address, &p.Reached, &hops, &p.Error) != nil || json.Unmarshal(hops, &p.Hops) != nil {
			platform.Error(w, 500, "Could not load the paths")
			return
		}
		out = append(out, p)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load the paths")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) traceLink(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	l, ok := m.readable(w, r)
	if !ok {
		return
	}
	if l.Problem != "" {
		platform.Error(w, 409, l.Problem)
		return
	}
	ctx := r.Context()
	if m.Agents.Call == nil || (m.Agents.Online != nil && !m.Agents.Online(ctx, l.SourceID)) {
		platform.Error(w, 409, l.Source+" is not connected")
		return
	}
	// One capture of a link each ten seconds, on any Core.
	tag, err := m.DB.Exec(ctx, `UPDATE netmesh_links SET path_at=$2 WHERE id=$1 AND (path_at IS NULL OR path_at < $3)`, l.ID, m.now(), m.now().Add(-10*time.Second))
	if err != nil {
		platform.Error(w, 500, "Could not capture the path")
		return
	}
	if tag.RowsAffected() == 0 {
		w.Header().Set("Retry-After", "10")
		platform.Error(w, 429, "This link's path was captured a moment ago; try again shortly")
		return
	}
	p, err := m.capture(ctx, l.SourceID, l.ID, "manual")
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "netmesh.trace", l.ID, outcome)
	if err != nil {
		platform.Error(w, 502, clip(err.Error(), 300))
		return
	}
	platform.JSON(w, 200, p)
}

// Cell is a link in the matrix: its Stats over the window and over the
// window before it.
type Cell struct {
	LinkID   string `json:"linkId"`
	SourceID string `json:"sourceId"`
	// TargetID is the server's ID, or target:<name>.
	TargetID string `json:"targetId"`
	State    string `json:"state"`
	OneWay   bool   `json:"oneWay"`
	Now      *Stats `json:"now"`
	Before   *Stats `json:"before"`
}

// Node is a row or column of the matrix.
type Node struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	External bool   `json:"external"`
}

// Matrix is a group's links, every server against every other.
type Matrix struct {
	GroupID string    `json:"groupId"`
	Window  string    `json:"window"`
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Nodes   []Node    `json:"nodes"`
	Cells   []Cell    `json:"cells"`
}

var windows = map[string]time.Duration{"15m": 15 * time.Minute, "1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}

func (m *Module) matrix(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name := or(q.Get("window"), "1h")
	span, ok := windows[name]
	if !ok {
		platform.Error(w, 400, "Choose the window: 15m, 1h, 6h, 24h, 7d or 30d")
		return
	}
	if !uuidText.MatchString(q.Get("group")) {
		platform.Error(w, 400, "Choose a group")
		return
	}
	links, err := m.visibleLinks(r, `AND g.id::text=$1`, q.Get("group"))
	if err != nil {
		platform.Error(w, 500, "Could not load the matrix")
		return
	}
	ctx := r.Context()
	settings, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not load the matrix")
		return
	}
	to := m.now().UTC()
	from := to.Add(-span)
	table, _ := m.table(from.Add(-span), span, settings)
	ids := make([]string, len(links))
	for i, l := range links {
		ids[i] = l.ID
	}
	load := func(from, to time.Time) (map[string]*Stats, error) {
		rows, err := m.DB.Query(ctx, `SELECT link_id::text,`+sums+` FROM `+table+` WHERE link_id=ANY($1::text[]::uuid[]) AND at>=$2 AND at<$3 GROUP BY 1`, ids, from, to)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := map[string]*Stats{}
		for rows.Next() {
			var id string
			var a, b, c, d, e, f, g int
			if err := rows.Scan(&id, &a, &b, &c, &d, &e, &f, &g); err != nil {
				return nil, err
			}
			s := stats(a, b, c, d, e, f, g)
			out[id] = &s
		}
		return out, rows.Err()
	}
	now, err := load(from, to)
	var before map[string]*Stats
	if err == nil {
		before, err = load(from.Add(-span), from)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the matrix")
		return
	}
	out := Matrix{GroupID: q.Get("group"), Window: name, From: from, To: to, Nodes: []Node{}, Cells: []Cell{}}
	seen := map[string]bool{}
	node := func(id, name string, external bool) {
		if !seen[id] {
			seen[id] = true
			out.Nodes = append(out.Nodes, Node{id, name, external})
		}
	}
	for _, l := range links {
		target := l.TargetID
		if target == "" {
			target = "target:" + l.Target
		}
		node(l.SourceID, l.Source, false)
		node(target, l.Target, l.TargetID == "")
		out.Cells = append(out.Cells, Cell{LinkID: l.ID, SourceID: l.SourceID, TargetID: target, State: l.State, OneWay: l.OneWay, Now: now[l.ID], Before: before[l.ID]})
	}
	sort.SliceStable(out.Nodes, func(a, b int) bool {
		if out.Nodes[a].External != out.Nodes[b].External {
			return !out.Nodes[a].External
		}
		return strings.ToLower(out.Nodes[a].Name) < strings.ToLower(out.Nodes[b].Name)
	})
	platform.JSON(w, 200, out)
}

// Overview is the page's first view.
type Overview struct {
	// Links counts links by state, OneWay the pairs only one direction of
	// which answers.
	Links  map[string]int `json:"links"`
	OneWay int            `json:"oneWay"`
	Groups int            `json:"groups"`
	// Servers counts servers in groups or with network probes, Probing
	// those whose agent runs them.
	Servers int `json:"servers"`
	Probing int `json:"probing"`
	// Worst are the links in most trouble, at most ten.
	Worst []Link `json:"worst"`
	// Manage says the caller may change groups, addresses and settings.
	Manage bool `json:"manage"`
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	links, err := m.visibleLinks(r, "")
	if err != nil {
		platform.Error(w, 500, "Could not load network quality")
		return
	}
	groups, err := m.visibleGroups(r)
	if err != nil {
		platform.Error(w, 500, "Could not load network quality")
		return
	}
	hosts, err := m.visibleHosts(r)
	if err != nil {
		platform.Error(w, 500, "Could not load network quality")
		return
	}
	u := platform.CurrentUser(r)
	out := Overview{Manage: u.Role == "admin" || (m.HasRight != nil && m.HasRight(r.Context(), u.ID, ManageRight)), Links: map[string]int{}, Groups: len(groups), Servers: len(hosts), Worst: []Link{}}
	for _, s := range states {
		out.Links[s] = 0
	}
	for _, h := range hosts {
		if h.Probes {
			out.Probing++
		}
	}
	for _, l := range links {
		out.Links[l.State]++
		if l.OneWay && l.ID < l.ReverseID {
			out.OneWay++
		}
		if l.State == Down || l.State == Degraded || l.State == Unreachable {
			out.Worst = append(out.Worst, l)
		}
	}
	rank := map[string]int{Down: 0, Degraded: 1, Unreachable: 2}
	sort.SliceStable(out.Worst, func(a, b int) bool {
		x, y := out.Worst[a], out.Worst[b]
		if rank[x.State] != rank[y.State] {
			return rank[x.State] < rank[y.State]
		}
		if orPtr(x.Loss, 0) != orPtr(y.Loss, 0) {
			return orPtr(x.Loss, 0) > orPtr(y.Loss, 0)
		}
		return orPtr(x.P95Ms, 0) > orPtr(y.P95Ms, 0)
	})
	out.Worst = out.Worst[:min(len(out.Worst), 10)]
	platform.JSON(w, 200, out)
}

// Host is a server that measures or is measured.
type Host struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Probes says its agent runs with -network-probes.
	Probes bool `json:"probes"`
	// Address is where the others reach the server: Override, the address
	// set here, or else Peer, the one its agent connects to Core from.
	// Addresses are what the server says, only shown: nothing is sent to
	// one until an administrator sets it.
	Address   string   `json:"address"`
	Addresses []string `json:"addresses"`
	Peer      string   `json:"peer"`
	Override  string   `json:"override"`
	// EchoPort is where it answers UDP echoes, 0 when it does not.
	EchoPort int `json:"echoPort"`
	// Problem is what the server cannot do, PlanError why it refused its
	// plan; Current says it runs the plan it should.
	Problem   string `json:"problem"`
	PlanError string `json:"planError"`
	Current   bool   `json:"current"`
	// Slowed says its links are measured less often than their groups ask,
	// to stay within the packet limit.
	Slowed           bool       `json:"slowed"`
	PacketsPerSecond float64    `json:"packetsPerSecond"`
	LastResults      *time.Time `json:"lastResults"`
	Groups           []string   `json:"groups"`
}

func (m *Module) visibleHosts(r *http.Request) ([]Host, error) {
	ctx := r.Context()
	hosts, err := m.hosts(ctx)
	if err != nil {
		return nil, err
	}
	groups, err := m.groups(ctx, m.DB, "")
	if err != nil {
		return nil, err
	}
	reach := platform.Reaching(r, "read")
	out := []Host{}
	for id, h := range hosts {
		x := Host{ID: id, Name: h.name, Probes: h.probes, Address: h.address(), Addresses: h.addresses, Peer: h.peer, Override: h.override, EchoPort: h.echo, Problem: h.problem, PlanError: h.planError,
			Current: h.probes && h.running == h.version, Slowed: h.stretched, PacketsPerSecond: h.pps, LastResults: h.last, Groups: []string{}}
		for _, g := range groups {
			if g.has(h) {
				x.Groups = append(x.Groups, g.Name)
			}
		}
		if (h.probes || len(x.Groups) > 0) && reach("server", id) {
			out = append(out, x)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if x, y := strings.ToLower(out[a].Name), strings.ToLower(out[b].Name); x != y {
			return x < y
		}
		return out[a].ID < out[b].ID
	})
	return out, nil
}

func (m *Module) listHosts(w http.ResponseWriter, r *http.Request) {
	list, err := m.visibleHosts(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the servers")
		return
	}
	platform.JSON(w, 200, list)
}

// HostInput sets where a server is reached; empty goes back to where its
// agent connects from.
type HostInput struct {
	Override string `json:"override"`
}

func (m *Module) updateHost(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in HostInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if !uuidText.MatchString(id) || !platform.Reaching(r, "write")("server", id) {
		platform.Error(w, 404, "Server not found")
		return
	}
	in.Override = strings.TrimSpace(in.Override)
	if a, err := netip.ParseAddr(in.Override); err == nil {
		if why := netmesh.Refused(a); why != "" || a.Zone() != "" {
			platform.Error(w, 400, in.Override+" "+or(why, "is a link-local address")+", which probes never reach")
			return
		}
		in.Override = a.Unmap().String()
	} else if in.Override != "" && (!targetHost.MatchString(in.Override) || strings.EqualFold(in.Override, "localhost") || strings.Trim(in.Override, "0123456789.") == "") {
		platform.Error(w, 400, "Enter a host name or an address")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the address")
		return
	}
	defer tx.Rollback(ctx)
	var before string
	_ = tx.QueryRow(ctx, `SELECT address_override FROM netmesh_hosts WHERE environment_id=$1`, id).Scan(&before)
	tag, err := tx.Exec(ctx, `INSERT INTO netmesh_hosts(environment_id,address_override) SELECT id,$2 FROM environments WHERE id=$1 ON CONFLICT(environment_id) DO UPDATE SET address_override=$2`, id, in.Override)
	if err == nil && tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Server not found")
		return
	}
	if err != nil || platform.AuditTx(ctx, tx, r, "netmesh.host.update", id, "success", HostInput{before}, in) != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the address")
		return
	}
	m.changed()
	platform.JSON(w, 200, in)
}
