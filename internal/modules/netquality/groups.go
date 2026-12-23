package netquality

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/netmesh"
	"wemanageit/internal/platform"
)

// Target is something outside WeManageIt every member measures.
type Target struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// Group is servers that measure the network between them.
type Group struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	// Topology is full (every pair), hub (every member with each hub) or
	// custom (the pairs given).
	Topology string `json:"topology"`
	// Members are server IDs; servers with one of Tags join too.
	Members []string `json:"members"`
	Tags    []string `json:"tags"`
	Hubs    []string `json:"hubs"`
	Pairs   []Pair   `json:"pairs"`
	Targets []Target `json:"targets"`
	// Method is icmp, tcp (to Port) or udp (to each server's echo port).
	Method string `json:"method"`
	Port   int    `json:"port"`
	// IntervalSeconds between rounds (5 to 60), Count packets in each (1 to
	// 20) of Size bytes (0 to 1400), each waited for TimeoutMs (100 to 5000).
	IntervalSeconds int `json:"intervalSeconds"`
	Count           int `json:"count"`
	Size            int `json:"size"`
	TimeoutMs       int `json:"timeoutMs"`
	// Prefer chooses the address servers are reached at: private or public.
	Prefer string `json:"prefer"`
	// MaxLinks bounds the group's links, counting both directions; a full
	// mesh past it is sampled.
	MaxLinks int `json:"maxLinks"`
	// Thresholds of a degraded link: 95th percentile round trip and jitter
	// in milliseconds (0 turns one off) and loss percent.
	WarnRTTMs    float64 `json:"warnRttMs"`
	WarnLoss     float64 `json:"warnLoss"`
	WarnJitterMs float64 `json:"warnJitterMs"`
	// Breaches and Recoveries are the rounds in a row that change a link's
	// state (1 to 20).
	Breaches     int  `json:"breaches"`
	Recoveries   int  `json:"recoveries"`
	Alerts       bool `json:"alerts"`
	CapturePaths bool `json:"capturePaths"`
	Revision     int  `json:"revision"`
	// Links counts the group's links by state, Possible the links its
	// topology would have without MaxLinks (0 until the first plan), and
	// MemberCount its servers, with those that joined by tag.
	Links       map[string]int `json:"links"`
	Possible    int            `json:"possible"`
	MemberCount int            `json:"memberCount"`
	CreatedAt   time.Time      `json:"createdAt"`
	UpdatedAt   time.Time      `json:"updatedAt"`
	echoKey     string
}

// GroupInput creates or changes a group. Fields left out take the defaults
// of DefaultGroup.
type GroupInput struct {
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Enabled         *bool    `json:"enabled"`
	Topology        string   `json:"topology"`
	Members         []string `json:"members"`
	Tags            []string `json:"tags"`
	Hubs            []string `json:"hubs"`
	Pairs           []Pair   `json:"pairs"`
	Targets         []Target `json:"targets"`
	Method          string   `json:"method"`
	Port            int      `json:"port"`
	IntervalSeconds int      `json:"intervalSeconds"`
	Count           int      `json:"count"`
	Size            *int     `json:"size"`
	TimeoutMs       int      `json:"timeoutMs"`
	Prefer          string   `json:"prefer"`
	MaxLinks        int      `json:"maxLinks"`
	WarnRTTMs       *float64 `json:"warnRttMs"`
	WarnLoss        *float64 `json:"warnLoss"`
	WarnJitterMs    *float64 `json:"warnJitterMs"`
	Breaches        int      `json:"breaches"`
	Recoveries      int      `json:"recoveries"`
	Alerts          *bool    `json:"alerts"`
	CapturePaths    *bool    `json:"capturePaths"`
	Revision        int      `json:"revision"`
}

func or[T comparable](v, fallback T) T {
	var zero T
	if v == zero {
		return fallback
	}
	return v
}

func orPtr[T any](v *T, fallback T) T {
	if v == nil {
		return fallback
	}
	return *v
}

var targetHost = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// group turns an input into a group with the defaults filled in, or says
// what is wrong with it.
func (in GroupInput) group() (Group, string) {
	g := Group{Name: strings.TrimSpace(in.Name), Description: strings.TrimSpace(in.Description), Enabled: orPtr(in.Enabled, true), Topology: or(in.Topology, Full),
		Members: unique(in.Members), Tags: unique(in.Tags), Hubs: unique(in.Hubs), Pairs: []Pair{}, Targets: []Target{}, Method: or(in.Method, "icmp"), Port: in.Port,
		IntervalSeconds: or(in.IntervalSeconds, 15), Count: or(in.Count, 5), Size: orPtr(in.Size, 56), TimeoutMs: or(in.TimeoutMs, 1000), Prefer: or(in.Prefer, "private"),
		MaxLinks: or(in.MaxLinks, 200), WarnRTTMs: orPtr(in.WarnRTTMs, 250), WarnLoss: orPtr(in.WarnLoss, 5), WarnJitterMs: orPtr(in.WarnJitterMs, 50),
		Breaches: or(in.Breaches, 3), Recoveries: or(in.Recoveries, 3), Alerts: orPtr(in.Alerts, true), CapturePaths: orPtr(in.CapturePaths, true), Revision: in.Revision}
	servers := func(list []string) bool {
		return !slices.ContainsFunc(list, func(id string) bool { return !uuidText.MatchString(id) })
	}
	switch {
	case g.Name == "" || utf8.RuneCountInString(g.Name) > 80:
		return g, "Use a name of 1 to 80 characters"
	case utf8.RuneCountInString(g.Description) > 500:
		return g, "Use a description of up to 500 characters"
	case !slices.Contains([]string{Full, Hub, Custom}, g.Topology):
		return g, "Choose the topology: full, hub or custom"
	case !servers(g.Members) || !servers(g.Hubs):
		return g, "Members and hubs are server IDs"
	case len(g.Members) > 500 || len(g.Tags) > 20:
		return g, "Use up to 500 members and 20 tags"
	case len(g.Members) == 0 && len(g.Tags) == 0:
		return g, "Choose at least one server or tag"
	case g.Topology == Hub && len(g.Hubs) == 0:
		return g, "Choose at least one hub"
	case len(g.Hubs) > 20:
		return g, "Use up to 20 hubs"
	case g.Topology == Custom && len(in.Pairs) == 0 && len(in.Targets) == 0:
		return g, "Add at least one pair or target"
	case len(in.Pairs) > MaxLinks/2:
		return g, "Use up to 1000 pairs"
	case len(in.Targets) > 50:
		return g, "Use up to 50 targets"
	case !slices.Contains([]string{"icmp", "tcp", "udp"}, g.Method):
		return g, "Choose the method: icmp, tcp or udp"
	case g.Method == "tcp" && (g.Port < 1 || g.Port > 65535):
		return g, "Enter the TCP port to connect to, from 1 to 65535"
	case g.IntervalSeconds < 5 || g.IntervalSeconds > 60:
		return g, "Measure every 5 to 60 seconds"
	case g.Count < 1 || g.Count > 20:
		return g, "Send 1 to 20 packets in each round"
	case g.Size < 0 || g.Size > 1400:
		return g, "Use packets of 0 to 1400 bytes"
	case g.TimeoutMs < 100 || g.TimeoutMs > 5000:
		return g, "Wait 100 to 5000 milliseconds for each answer"
	case g.Prefer != "private" && g.Prefer != "public":
		return g, "Prefer private or public addresses"
	case g.MaxLinks < 2 || g.MaxLinks > MaxLinks:
		return g, "Allow 2 to 2000 links"
	case !(g.WarnRTTMs >= 0 && g.WarnRTTMs <= 60000) || !(g.WarnJitterMs >= 0 && g.WarnJitterMs <= 60000):
		return g, "Use latency and jitter thresholds of 0 to 60000 milliseconds"
	case !(g.WarnLoss > 0 && g.WarnLoss <= 100):
		return g, "Use a loss threshold above 0 and up to 100 percent"
	case g.Breaches < 1 || g.Breaches > 20 || g.Recoveries < 1 || g.Recoveries > 20:
		return g, "Change a link's state after 1 to 20 rounds"
	}
	if g.Method != "tcp" {
		g.Port = 0
	}
	if g.Topology != Hub {
		g.Hubs = []string{}
	}
	for _, t := range g.Tags {
		if utf8.RuneCountInString(t) > 40 {
			return g, "Tags have up to 40 characters"
		}
	}
	if g.Topology == Custom {
		seen := map[Pair]bool{}
		for _, p := range in.Pairs {
			if !uuidText.MatchString(p.A) || !uuidText.MatchString(p.B) || p.A == p.B {
				return g, "A pair is two different servers"
			}
			if p = p.sorted(); !seen[p] {
				seen[p] = true
				g.Pairs = append(g.Pairs, p)
			}
		}
	}
	names := map[string]bool{}
	for _, t := range in.Targets {
		t.Name, t.Address = strings.TrimSpace(t.Name), strings.TrimSpace(t.Address)
		t.Name = or(t.Name, t.Address)
		if utf8.RuneCountInString(t.Name) > 80 || names[t.Name] {
			return g, "Give each target its own name of up to 80 characters"
		}
		names[t.Name] = true
		// Agents check again, after resolving a name.
		if a, err := netip.ParseAddr(t.Address); err == nil {
			if why := netmesh.Refused(a); why != "" || a.Zone() != "" {
				return g, t.Address + " " + or(why, "is a link-local address") + ", which probes never reach"
			}
		} else if !targetHost.MatchString(t.Address) || strings.EqualFold(t.Address, "localhost") || strings.Trim(t.Address, "0123456789.") == "" {
			return g, "Enter each target as a host name or an address"
		}
		g.Targets = append(g.Targets, t)
	}
	return g, ""
}

func unique(list []string) []string {
	out := []string{}
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

const groupColumns = `SELECT g.id::text,g.name,g.description,g.enabled,g.topology,g.members::text[],g.tags,g.hubs::text[],g.pairs,g.targets,g.method,g.port,g.interval_s,g.count,
 g.size,g.timeout_ms,g.prefer,g.max_links,g.warn_rtt_ms,g.warn_loss,g.warn_jitter_ms,g.breaches,g.recoveries,g.alerts,g.capture_paths,g.echo_key,g.possible,g.revision,g.created_at,g.updated_at,
 (SELECT count(*) FROM environments e WHERE e.id=ANY(g.members) OR e.tags && g.tags)
 FROM netmesh_groups g `

func (m *Module) groups(ctx context.Context, q querier, where string, args ...any) ([]Group, error) {
	rows, err := q.Query(ctx, groupColumns+where+` ORDER BY lower(g.name),g.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		g := Group{Links: map[string]int{}}
		var pairs, targets []byte
		if err := rows.Scan(&g.ID, &g.Name, &g.Description, &g.Enabled, &g.Topology, &g.Members, &g.Tags, &g.Hubs, &pairs, &targets, &g.Method, &g.Port, &g.IntervalSeconds, &g.Count,
			&g.Size, &g.TimeoutMs, &g.Prefer, &g.MaxLinks, &g.WarnRTTMs, &g.WarnLoss, &g.WarnJitterMs, &g.Breaches, &g.Recoveries, &g.Alerts, &g.CapturePaths, &g.echoKey, &g.Possible,
			&g.Revision, &g.CreatedAt, &g.UpdatedAt, &g.MemberCount); err != nil {
			return nil, err
		}
		if err := errors.Join(json.Unmarshal(pairs, &g.Pairs), json.Unmarshal(targets, &g.Targets)); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (m *Module) listGroups(w http.ResponseWriter, r *http.Request) {
	list, err := m.visibleGroups(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the groups")
		return
	}
	platform.JSON(w, 200, list)
}

// visibleGroups are the groups a person sees: those with a server they
// reach, naming only servers they reach and counting only links they see.
func (m *Module) visibleGroups(r *http.Request) ([]Group, error) {
	list, err := m.groups(r.Context(), m.DB, "")
	if err != nil {
		return nil, err
	}
	links, err := m.visibleLinks(r, "")
	if err != nil {
		return nil, err
	}
	for i := range list {
		for _, s := range states {
			list[i].Links[s] = 0
		}
	}
	for _, l := range links {
		if i := slices.IndexFunc(list, func(g Group) bool { return g.ID == l.GroupID }); i >= 0 {
			list[i].Links[l.State]++
		}
	}
	reach := platform.Reaching(r, "read")
	if platform.Everything(reach) {
		return list, nil
	}
	hidden := func(id string) bool { return !reach("server", id) }
	out := []Group{}
	for _, g := range list {
		g.Members, g.Hubs = slices.DeleteFunc(g.Members, hidden), slices.DeleteFunc(g.Hubs, hidden)
		g.Pairs = slices.DeleteFunc(g.Pairs, func(p Pair) bool { return hidden(p.A) || hidden(p.B) })
		seen := 0
		for _, n := range g.Links {
			seen += n
		}
		if len(g.Members) == 0 && seen == 0 {
			continue
		}
		g.MemberCount, g.Possible = len(g.Members), 0
		out = append(out, g)
	}
	return out, nil
}

// serversExist checks that every named server exists.
func (m *Module) serversExist(ctx context.Context, g Group) string {
	ids := append(slices.Clone(g.Members), g.Hubs...)
	for _, p := range g.Pairs {
		ids = append(ids, p.A, p.B)
	}
	ids = unique(ids)
	var found int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM environments WHERE id::text=ANY($1)`, ids).Scan(&found); err != nil || found != len(ids) {
		return "One of the servers no longer exists"
	}
	return ""
}

// joinNamed makes hubs and the servers of pairs members, so naming a
// server once is enough.
func joinNamed(g *Group) {
	g.Members = append(g.Members, g.Hubs...)
	for _, p := range g.Pairs {
		g.Members = append(g.Members, p.A, p.B)
	}
	g.Members = unique(g.Members)
}

func (m *Module) decodeGroup(w http.ResponseWriter, r *http.Request) (Group, bool) {
	var in GroupInput
	if !platform.RequireRole(w, r, "admin") || !platform.Decode(w, r, &in) {
		return Group{}, false
	}
	g, msg := in.group()
	if msg == "" {
		joinNamed(&g)
		msg = m.serversExist(r.Context(), g)
	}
	if msg != "" {
		platform.Error(w, 400, msg)
		return Group{}, false
	}
	return g, true
}

const saveGroup = `INSERT INTO netmesh_groups(id,name,description,enabled,topology,members,tags,hubs,pairs,targets,method,port,interval_s,count,size,timeout_ms,prefer,max_links,
 warn_rtt_ms,warn_loss,warn_jitter_ms,breaches,recoveries,alerts,capture_paths,echo_key,created_by)
 VALUES($1,$2,$3,$4,$5,$6::text[]::uuid[],$7,$8::text[]::uuid[],$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27)`

func (g Group) args() []any {
	pairs, _ := json.Marshal(g.Pairs)
	targets, _ := json.Marshal(g.Targets)
	return []any{g.ID, g.Name, g.Description, g.Enabled, g.Topology, g.Members, g.Tags, g.Hubs, pairs, targets, g.Method, g.Port, g.IntervalSeconds, g.Count, g.Size, g.TimeoutMs, g.Prefer, g.MaxLinks,
		g.WarnRTTMs, g.WarnLoss, g.WarnJitterMs, g.Breaches, g.Recoveries, g.Alerts, g.CapturePaths}
}

// sealPurpose binds sealed echo keys to their group.
const sealPurpose = "netmesh.echo"

func (m *Module) createGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := m.decodeGroup(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	g.ID = platform.ID()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		platform.Error(w, 500, "Could not create the group")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not create the group")
		return
	}
	defer tx.Rollback(ctx)
	var count int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM netmesh_groups`).Scan(&count); err == nil && count >= 100 {
		platform.Error(w, 409, "There are already 100 groups; remove one first")
		return
	}
	if err == nil {
		_, err = tx.Exec(ctx, saveGroup, append(g.args(), m.Vault.SealBytesFor(sealPurpose, g.ID, key), platform.CurrentUser(r).Username)...)
	}
	if err != nil || platform.AuditTx(ctx, tx, r, "netmesh.group.create", g.ID, "success", nil, g) != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not create the group")
		return
	}
	m.changed()
	platform.JSON(w, 201, map[string]any{"id": g.ID, "revision": 1})
}

func (m *Module) oneGroup(ctx context.Context, q querier, id string) (Group, error) {
	list, err := m.groups(ctx, q, `WHERE g.id::text=$1`, id)
	if err != nil {
		return Group{}, err
	}
	if len(list) == 0 {
		return Group{}, pgx.ErrNoRows
	}
	return list[0], nil
}

func (m *Module) updateGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := m.decodeGroup(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the group")
		return
	}
	defer tx.Rollback(ctx)
	before, err := m.oneGroup(ctx, tx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Group not found")
		return
	}
	g.ID = before.ID
	err = tx.QueryRow(ctx, `UPDATE netmesh_groups SET name=$2,description=$3,enabled=$4,topology=$5,members=$6::text[]::uuid[],tags=$7,hubs=$8::text[]::uuid[],pairs=$9,targets=$10,method=$11,port=$12,
 interval_s=$13,count=$14,size=$15,timeout_ms=$16,prefer=$17,max_links=$18,warn_rtt_ms=$19,warn_loss=$20,warn_jitter_ms=$21,breaches=$22,recoveries=$23,alerts=$24,capture_paths=$25,
 revision=revision+1,updated_at=now() WHERE id=$1 AND revision=$26 RETURNING revision`, append(g.args(), g.Revision)...).Scan(&g.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "This group changed since you opened it; reload it")
		return
	}
	if err != nil || platform.AuditTx(ctx, tx, r, "netmesh.group.update", g.ID, "success", before, g) != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the group")
		return
	}
	m.changed()
	platform.JSON(w, 200, map[string]any{"id": g.ID, "revision": g.Revision})
}

func (m *Module) deleteGroup(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the group")
		return
	}
	defer tx.Rollback(ctx)
	before, err := m.oneGroup(ctx, tx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Group not found")
		return
	}
	if _, err = tx.Exec(ctx, `DELETE FROM netmesh_groups WHERE id=$1`, before.ID); err != nil ||
		platform.AuditTx(ctx, tx, r, "netmesh.group.delete", before.ID, "success", before, nil) != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the group")
		return
	}
	m.changed()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Preview is what a group would measure, before it is saved.
type Preview struct {
	Servers int `json:"servers"`
	// Links counts each direction; Possible is what the topology has
	// without the group's limit.
	Links    int  `json:"links"`
	Possible int  `json:"possible"`
	Sampled  bool `json:"sampled"`
	// PacketsPerSecond is the most one server of the group would send, and
	// BitsPerSecond the traffic of that server, both ways.
	PacketsPerSecond float64 `json:"packetsPerSecond"`
	BitsPerSecond    float64 `json:"bitsPerSecond"`
	// WithoutProbes counts the servers whose agent does not run network
	// probes.
	WithoutProbes int `json:"withoutProbes"`
}

func (m *Module) previewGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := m.decodeGroup(w, r)
	if !ok {
		return
	}
	var ids []string
	out := Preview{}
	if err := m.DB.QueryRow(r.Context(), `SELECT COALESCE(array_agg(e.id::text ORDER BY e.id),'{}'),count(*) FILTER (WHERE a.id IS NULL OR NOT ('network-probes'=ANY(COALESCE(a.options,'{}'))))
 FROM environments e LEFT JOIN agents a ON a.id=e.id AND NOT a.revoked WHERE e.id::text=ANY($1) OR e.tags && $2::text[]`, g.Members, g.Tags).Scan(&ids, &out.WithoutProbes); err != nil {
		platform.Error(w, 500, "Could not preview the group")
		return
	}
	edges, possible := groupEdges(g, ids)
	out.Servers, out.Links, out.Possible, out.Sampled = len(ids), len(edges), possible, possible > len(edges)
	per := map[string]int{}
	for _, e := range edges {
		per[e.source]++
	}
	most := 0
	for _, n := range per {
		most = max(most, n)
	}
	out.PacketsPerSecond = float64(most*g.Count) / float64(g.IntervalSeconds)
	// 28 bytes of IP and ICMP or UDP headers, sent and answered.
	out.BitsPerSecond = out.PacketsPerSecond * float64(g.Size+28) * 8 * 2
	platform.JSON(w, 200, out)
}

// edge is one direction to measure: to a server, or to a target.
type edge struct {
	source, target string
	external       *Target
}

// groupEdges lists what a group's servers measure, within its limit, and
// how many links it has without it. External targets come first: people
// named them.
func groupEdges(g Group, members []string) (out []edge, possible int) {
	sources := slices.Clone(members)
	slices.Sort(sources)
	if g.Topology == Hub && len(g.Targets) > 0 {
		// Only hubs measure external targets of a hub group.
		sources = slices.DeleteFunc(sources, func(id string) bool { return !slices.Contains(g.Hubs, id) })
	}
	for i := range g.Targets {
		for _, s := range sources {
			possible++
			if len(out) < g.MaxLinks {
				out = append(out, edge{source: s, external: &g.Targets[i]})
			}
		}
	}
	pairs, total := Mesh(g.Topology, members, g.Hubs, g.Pairs, (g.MaxLinks-len(out))/2)
	for _, p := range pairs {
		out = append(out, edge{source: p.A, target: p.B}, edge{source: p.B, target: p.A})
	}
	return out, possible + 2*total
}
