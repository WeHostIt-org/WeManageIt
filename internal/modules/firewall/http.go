package firewall

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// EngineBrief is an engine's state in a Server summary.
type EngineBrief struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Version string `json:"version,omitempty"`
}

// HostSummary is one Server on the Overview.
type HostSummary struct {
	EnvironmentID string        `json:"environmentId"`
	Name          string        `json:"name"`
	State         string        `json:"state"`
	Message       string        `json:"message"`
	Controlling   string        `json:"controlling"`
	Engines       []EngineBrief `json:"engines"`
	Rules         int           `json:"rules"`
	Conflicts     []string      `json:"conflicts"`
	CheckedAt     *time.Time    `json:"checkedAt"`
	ChangedAt     *time.Time    `json:"changedAt"`
	TookMillis    int           `json:"tookMillis"`
	AgentOnline   bool          `json:"agentOnline"`
	// StaleReason says why the data may be older than 5 seconds, when it
	// is known; the web marks data older than 5 seconds as stale.
	StaleReason string `json:"staleReason"`
}

// EngineHealth counts an engine across the Servers.
type EngineHealth struct {
	ID       string `json:"id"`
	Active   int    `json:"active"`
	Inactive int    `json:"inactive"`
	Problems int    `json:"problems"`
}

// Talker is an address or port with how many events it had.
type Talker struct {
	Address string `json:"address,omitempty"`
	Port    int    `json:"port,omitempty"`
	Proto   string `json:"proto,omitempty"`
	Events  int64  `json:"events"`
	Geo     string `json:"geo,omitempty"`
	ASN     int64  `json:"asn,omitempty"`
	ASOrg   string `json:"asOrg,omitempty"`
}

// HourPoint is blocked and allowed events in an hour.
type HourPoint struct {
	At      time.Time `json:"at"`
	Blocked int64     `json:"blocked"`
	Allowed int64     `json:"allowed"`
}

// LiveInfo tells the web how fresh it can expect data to be.
type LiveInfo struct {
	On                bool `json:"on"`
	MaxAgeSeconds     int  `json:"maxAgeSeconds"`
	BackgroundSeconds int  `json:"backgroundSeconds"`
}

// Overview is the Overview tab.
type Overview struct {
	Servers     []HostSummary  `json:"servers"`
	Reading     int            `json:"reading"`
	Unavailable int            `json:"unavailable"`
	Conflicts   int            `json:"conflicts"`
	Rules       int            `json:"rules"`
	Blocked     int            `json:"blocked"`
	Events24h   int64          `json:"events24h"`
	Blocked24h  int64          `json:"blocked24h"`
	Engines     []EngineHealth `json:"engines"`
	TopSources  []Talker       `json:"topSources"`
	TopPorts    []Talker       `json:"topPorts"`
	Hourly      []HourPoint    `json:"hourly"`
	Recent      []Event        `json:"recent"`
	Live        LiveInfo       `json:"live"`
	GeoIP       bool           `json:"geoip"`
	GeneratedAt time.Time      `json:"generatedAt"`
}

// HostView is one Server's firewall.
type HostView struct {
	HostSummary
	HostManagement bool                           `json:"hostManagement"`
	EngineDetails  []agentprotocol.FirewallEngine `json:"engineDetails"`
	RuleList       []agentprotocol.FirewallRule   `json:"ruleList"`
	Published      []agentprotocol.PublishedPort  `json:"published"`
	Truncated      bool                           `json:"truncated"`
	LogSource      string                         `json:"logSource"`
	DroppedEvents  int64                          `json:"droppedEvents"`
	Recent         []Event                        `json:"recent"`
	Live           LiveInfo                       `json:"live"`
	GeneratedAt    time.Time                      `json:"generatedAt"`
}

// liveMax reads ?max= (1–5 seconds; 5 when absent).
func liveMax(r *http.Request) time.Duration {
	n, _ := strconv.Atoi(r.URL.Query().Get("max"))
	if n < 1 || n > 5 {
		n = 5
	}
	return time.Duration(n) * time.Second
}

const summaryColumns = `e.id::text,e.name,COALESCE(f.state,'unknown'),COALESCE(f.message,''),COALESCE(f.controlling,''),COALESCE(f.engines,'[]'),
 COALESCE(jsonb_array_length(f.rules),0),COALESCE(f.conflicts,'[]'),f.checked_at,f.changed_at,COALESCE(f.took_ms,0),
 COALESCE((SELECT a.last_seen > now() - interval '90 seconds' AND NOT a.revoked FROM agents a WHERE a.id::text=substr(e.endpoint,9)),false)`

func scanSummary(row pgx.Row, s Settings, now time.Time) (HostSummary, error) {
	var h HostSummary
	var engines, conflicts []byte
	if err := row.Scan(&h.EnvironmentID, &h.Name, &h.State, &h.Message, &h.Controlling, &engines, &h.Rules, &conflicts, &h.CheckedAt, &h.ChangedAt, &h.TookMillis, &h.AgentOnline); err != nil {
		return h, err
	}
	var full []agentprotocol.FirewallEngine
	_ = json.Unmarshal(engines, &full)
	h.Engines = []EngineBrief{}
	for _, e := range full {
		h.Engines = append(h.Engines, EngineBrief{ID: e.ID, State: e.State, Version: e.Version})
	}
	h.Conflicts = []string{}
	_ = json.Unmarshal(conflicts, &h.Conflicts)
	h.StaleReason = staleReason(h, s, now)
	return h, nil
}

// staleReason explains data older than LiveMax, or is empty.
func staleReason(h HostSummary, s Settings, now time.Time) string {
	switch {
	case h.CheckedAt == nil:
		return "Not read yet"
	case now.Sub(*h.CheckedAt) <= LiveMax:
		return ""
	case !h.AgentOnline:
		return "The agent is offline"
	case h.State != agentprotocol.FirewallOK && h.Message != "":
		return h.Message
	case !s.Live:
		return "Live reads are turned off in the firewall settings; Servers are read every " + strconv.Itoa(s.BackgroundSeconds) + " seconds"
	}
	return "Read in the background every " + strconv.Itoa(s.BackgroundSeconds) + " seconds"
}

// watch reads, in the background, the Servers someone is looking at whose
// data is older than max: the live part of a view.
func (m *Module) watch(ctx context.Context, s Settings, servers []HostSummary, max time.Duration) {
	if !s.Live || m.State == nil {
		return
	}
	for _, h := range servers {
		if h.CheckedAt != nil && m.now().Sub(*h.CheckedAt) < max {
			continue
		}
		if h.State == agentprotocol.FirewallUnavailable && h.CheckedAt != nil && m.now().Sub(*h.CheckedAt) < time.Minute {
			// A Server that cannot be read is not asked again every second.
			continue
		}
		t, err := m.targetOf(ctx, h.EnvironmentID)
		if err != nil {
			continue
		}
		go func(t target) {
			c, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
			defer cancel()
			_ = m.read(c, t)
		}(t)
	}
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the firewall settings")
		return
	}
	now := m.now().UTC()
	rows, err := m.DB.Query(ctx, `SELECT `+summaryColumns+` FROM environments e
 JOIN host_management h ON h.environment_id=e.id AND h.enabled
 LEFT JOIN fw_hosts f ON f.environment_id=e.id WHERE e.endpoint LIKE 'agent://%' ORDER BY e.name`)
	if err != nil {
		platform.Error(w, 500, "Could not read the firewall")
		return
	}
	visible := m.visibleTo(ctx, u)
	o := Overview{Servers: []HostSummary{}, Engines: []EngineHealth{}, TopSources: []Talker{}, TopPorts: []Talker{}, Recent: []Event{}, GeneratedAt: now,
		Live: LiveInfo{On: s.Live, MaxAgeSeconds: int(LiveMax / time.Second), BackgroundSeconds: s.BackgroundSeconds}, GeoIP: s.GeoIP}
	health := map[string]*EngineHealth{}
	var envs []string
	for rows.Next() {
		h, err := scanSummary(rows, s, now)
		if err != nil || !visible(h.EnvironmentID) {
			continue
		}
		o.Servers = append(o.Servers, h)
		envs = append(envs, h.EnvironmentID)
		switch h.State {
		case agentprotocol.FirewallOK:
			o.Reading++
		case agentprotocol.FirewallUnavailable, agentprotocol.FirewallError:
			o.Unavailable++
		}
		if len(h.Conflicts) > 0 {
			o.Conflicts++
		}
		o.Rules += h.Rules
		for _, e := range h.Engines {
			eh := health[e.ID]
			if eh == nil {
				eh = &EngineHealth{ID: e.ID}
				health[e.ID] = eh
			}
			switch e.State {
			case agentprotocol.FirewallOK:
				eh.Active++
			case agentprotocol.FirewallInactive:
				eh.Inactive++
			case agentprotocol.FirewallError:
				eh.Problems++
			}
		}
	}
	rows.Close()
	for _, id := range engineOrder {
		if eh := health[id]; eh != nil && eh.Active+eh.Inactive+eh.Problems > 0 {
			o.Engines = append(o.Engines, *eh)
		}
	}
	if r.URL.Query().Get("live") == "1" {
		m.watch(ctx, s, o.Servers, liveMax(r))
	}
	if envs == nil {
		envs = []string{}
	}
	all := u.Role == "admin" || m.CanRead == nil
	scope := `(environment_id::text = ANY($2) OR ($3 AND environment_id IS NULL))`
	since := now.Add(-24 * time.Hour)
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(sum(weight),0),COALESCE(sum(weight) FILTER (WHERE action IN ('block','ban')),0) FROM sec_events WHERE at>=$1 AND `+scope, since, envs, all).Scan(&o.Events24h, &o.Blocked24h)
	geo := m.geoLookup()
	if rows, err := m.DB.Query(ctx, `SELECT host(src_ip),ip_truncated,sum(weight) n FROM sec_events WHERE at>=$1 AND src_ip IS NOT NULL AND action IN ('block','ban') AND `+scope+`
 GROUP BY 1,2 ORDER BY n DESC LIMIT 10`, since, envs, all); err == nil {
		for rows.Next() {
			var t Talker
			var truncated bool
			if rows.Scan(&t.Address, &truncated, &t.Events) == nil {
				if geo != nil {
					if a, err := netip.ParseAddr(t.Address); err == nil {
						t.Geo, t.ASN, t.ASOrg = geo.lookup(a)
					}
				}
				if truncated {
					if p, err := TruncatedPrefix(t.Address); err == nil {
						t.Address = p.String()
					}
				}
				o.TopSources = append(o.TopSources, t)
			}
		}
		rows.Close()
	}
	if rows, err := m.DB.Query(ctx, `SELECT port,proto,sum(weight) n FROM sec_events WHERE at>=$1 AND port IS NOT NULL AND action IN ('block','ban') AND `+scope+`
 GROUP BY 1,2 ORDER BY n DESC LIMIT 10`, since, envs, all); err == nil {
		for rows.Next() {
			var t Talker
			if rows.Scan(&t.Port, &t.Proto, &t.Events) == nil {
				o.TopPorts = append(o.TopPorts, t)
			}
		}
		rows.Close()
	}
	o.Hourly = m.hourly(ctx, envs, all)
	o.Recent, _ = m.queryEvents(ctx, eventFilter{Envs: envs, All: all, Limit: 20})
	blocks, _ := m.collectBlocks(ctx)
	seen := map[string]bool{}
	for _, b := range blocks {
		if visible(b.EnvironmentID) {
			seen[normalizeAddress(b.Address)] = true
		}
	}
	o.Blocked = len(seen)
	platform.JSON(w, 200, o)
}

// engineOrder is the order engines are listed in.
var engineOrder = []string{agentprotocol.EngineNftables, agentprotocol.EngineUFW, agentprotocol.EngineIptables, agentprotocol.EngineIp6tables,
	agentprotocol.EngineFirewalld, agentprotocol.EngineDocker, agentprotocol.EngineFail2ban, agentprotocol.EngineCrowdSec, agentprotocol.EngineProxmox}

// hourly is blocked and allowed events per hour over 24 hours.
func (m *Module) hourly(ctx context.Context, envs []string, all bool) []HourPoint {
	end := m.now().UTC().Truncate(time.Hour)
	start := end.Add(-23 * time.Hour)
	by := map[time.Time]HourPoint{}
	rows, err := m.DB.Query(ctx, `SELECT date_trunc('hour',at),COALESCE(sum(weight) FILTER (WHERE action IN ('block','ban')),0),COALESCE(sum(weight) FILTER (WHERE action='allow'),0)
 FROM sec_events WHERE at>=$1 AND (environment_id::text = ANY($2) OR ($3 AND environment_id IS NULL)) GROUP BY 1`, start, envs, all)
	if err == nil {
		for rows.Next() {
			var p HourPoint
			if rows.Scan(&p.At, &p.Blocked, &p.Allowed) == nil {
				by[p.At.UTC()] = p
			}
		}
		rows.Close()
	}
	out := make([]HourPoint, 0, 24)
	for t := start; !t.After(end); t = t.Add(time.Hour) {
		p := by[t]
		p.At = t
		out = append(out, p)
	}
	return out
}

// eventFilter narrows an event list.
type eventFilter struct {
	Envs           []string
	All            bool
	Source, Action string
	// Sources, when Source is empty, keeps events of any of them.
	Sources []string
	Prefix  *netip.Prefix
	// Before is the ID of the last event of the previous page: events are
	// newest first by event time (not by when they were stored), and the
	// next page starts after that event.
	Before int64
	Limit  int
	// From and Until, when set, keep events of that time window.
	From, Until *time.Time
}

func (m *Module) queryEvents(ctx context.Context, f eventFilter) ([]Event, error) {
	var prefix *string
	if f.Prefix != nil {
		p := f.Prefix.String()
		prefix = &p
	}
	sources := f.Sources
	if f.Source != "" {
		sources = []string{f.Source}
	}
	if sources == nil {
		sources = []string{}
	}
	rows, err := m.DB.Query(ctx, `SELECT s.id,s.at,s.source,s.action,COALESCE(host(s.src_ip),''),COALESCE(host(s.dst_ip),''),s.ip_truncated,COALESCE(s.port,0),s.proto,s.rule,
 COALESCE(s.environment_id::text,''),COALESCE(e.name,''),s.geo,COALESCE(s.asn,0),s.as_org,s.confidence,s.weight,s.host,s.method,s.path,COALESCE(s.status,0),s.user_agent
 FROM sec_events s LEFT JOIN environments e ON e.id=s.environment_id
 WHERE (s.environment_id::text = ANY($1) OR ($2 AND s.environment_id IS NULL)) AND (cardinality($3::text[])=0 OR s.source=ANY($3)) AND ($4='' OR s.action=$4)
 AND ($5::cidr IS NULL OR s.src_ip <<= $5::cidr OR s.src_ip >>= $5::cidr)
 AND ($6=0 OR (s.at,s.id) < (SELECT b.at,b.id FROM sec_events b WHERE b.id=$6))
 AND ($8::timestamptz IS NULL OR s.at>=$8) AND ($9::timestamptz IS NULL OR s.at<=$9) ORDER BY s.at DESC,s.id DESC LIMIT $7`,
		f.Envs, f.All, sources, f.Action, prefix, f.Before, f.Limit, f.From, f.Until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		var conf *int16
		if err := rows.Scan(&e.ID, &e.At, &e.Source, &e.Action, &e.SrcIP, &e.DstIP, &e.Truncated, &e.Port, &e.Proto, &e.Rule, &e.EnvironmentID, &e.Server, &e.Geo, &e.ASN, &e.ASOrg, &conf, &e.Weight, &e.Host, &e.Method, &e.Path, &e.Status, &e.UserAgent); err != nil {
			return nil, err
		}
		if conf != nil {
			c := int(*conf)
			e.Confidence = &c
		}
		if e.Truncated {
			if p, err := TruncatedPrefix(e.SrcIP); err == nil && e.SrcIP != "" {
				e.SrcIP = p.String()
			}
			if p, err := TruncatedPrefix(e.DstIP); err == nil && e.DstIP != "" {
				e.DstIP = p.String()
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// visibleEnvs are the Servers a person may read (all of them for nil
// CanRead and administrators).
func (m *Module) visibleEnvs(ctx context.Context, u platform.User) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM environments`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	visible := m.visibleTo(ctx, u)
	out := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && visible(id) {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

func (m *Module) listEvents(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	q := r.URL.Query()
	f := eventFilter{Source: q.Get("source"), Action: q.Get("action"), All: u.Role == "admin" || m.CanRead == nil}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 200
	}
	f.Before, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	if s := strings.TrimSpace(q.Get("q")); s != "" {
		p, err := parseQuery(s)
		if err != nil {
			platform.Error(w, 400, "Search for an address or a range")
			return
		}
		f.Prefix = &p
	}
	envs, err := m.visibleEnvs(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read security events")
		return
	}
	if env := q.Get("environment"); env != "" {
		ok := false
		for _, e := range envs {
			ok = ok || e == env
		}
		if !ok {
			platform.Error(w, 403, "You do not have permission for this operation")
			return
		}
		envs, f.All = []string{env}, false
	}
	f.Envs = envs
	out, err := m.queryEvents(ctx, f)
	if err != nil {
		platform.Error(w, 500, "Could not read security events")
		return
	}
	platform.JSON(w, 200, out)
}

// view is one Server's firewall as last read.
func (m *Module) view(ctx context.Context, env string, s Settings) (HostView, error) {
	now := m.now().UTC()
	v := HostView{EngineDetails: []agentprotocol.FirewallEngine{}, RuleList: []agentprotocol.FirewallRule{}, Published: []agentprotocol.PublishedPort{}, Recent: []Event{},
		Live: LiveInfo{On: s.Live, MaxAgeSeconds: int(LiveMax / time.Second), BackgroundSeconds: s.BackgroundSeconds}, GeneratedAt: now}
	h, err := scanSummary(m.DB.QueryRow(ctx, `SELECT `+summaryColumns+` FROM environments e LEFT JOIN fw_hosts f ON f.environment_id=e.id WHERE e.id::text=$1`, env), s, now)
	if err != nil {
		return v, err
	}
	v.HostSummary = h
	_ = m.DB.QueryRow(ctx, `SELECT enabled FROM host_management WHERE environment_id::text=$1`, env).Scan(&v.HostManagement)
	var engines, rules, published []byte
	err = m.DB.QueryRow(ctx, `SELECT engines,rules,published,truncated,log_source,dropped_events FROM fw_hosts WHERE environment_id::text=$1`, env).
		Scan(&engines, &rules, &published, &v.Truncated, &v.LogSource, &v.DroppedEvents)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return v, err
	}
	_ = json.Unmarshal(engines, &v.EngineDetails)
	_ = json.Unmarshal(rules, &v.RuleList)
	_ = json.Unmarshal(published, &v.Published)
	if v.EngineDetails == nil {
		v.EngineDetails = []agentprotocol.FirewallEngine{}
	}
	if v.RuleList == nil {
		v.RuleList = []agentprotocol.FirewallRule{}
	}
	if v.Published == nil {
		v.Published = []agentprotocol.PublishedPort{}
	}
	sort.SliceStable(v.EngineDetails, func(i, j int) bool { return engineRank(v.EngineDetails[i].ID) < engineRank(v.EngineDetails[j].ID) })
	v.Recent, err = m.queryEvents(ctx, eventFilter{Envs: []string{env}, Limit: 50})
	return v, err
}

func engineRank(id string) int {
	for i, e := range engineOrder {
		if e == id {
			return i
		}
	}
	return len(engineOrder)
}

func (m *Module) host(w http.ResponseWriter, r *http.Request) {
	ctx, env := r.Context(), r.PathValue("id")
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the firewall settings")
		return
	}
	if r.URL.Query().Get("live") == "1" && s.Live && m.State != nil {
		if t, err := m.targetOf(ctx, env); err == nil {
			// Wait up to 3 seconds for a fresh read; a slower one finishes in
			// the background and the next poll shows it.
			done := make(chan struct{})
			go func() {
				c, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
				defer cancel()
				m.readIfStale(c, t, liveMax(r))
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
			case <-ctx.Done():
			}
		}
	}
	v, err := m.view(ctx, env, s)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Server not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the firewall")
		return
	}
	platform.JSON(w, 200, v)
}

// refresh reads a Server's firewall now. It changes nothing on the Server.
func (m *Module) refresh(w http.ResponseWriter, r *http.Request) {
	ctx, env := r.Context(), r.PathValue("id")
	t, err := m.targetOf(ctx, env)
	if err != nil {
		platform.Error(w, 409, errNoServer.Error())
		return
	}
	if m.State == nil {
		platform.Error(w, 502, "Agent transport unavailable")
		return
	}
	if err = m.read(ctx, t); err != nil {
		platform.Error(w, 500, "Could not keep what the agent answered")
		return
	}
	s, _ := m.Settings(ctx)
	v, err := m.view(ctx, env, s)
	if err != nil {
		platform.Error(w, 500, "Could not read the firewall")
		return
	}
	platform.JSON(w, 200, v)
}

// Engine describes a firewall engine: its support tier, what this version
// can do with it, and how fresh its data is.
type Engine struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Tier         int      `json:"tier"`
	Available    bool     `json:"available"`
	Capabilities []string `json:"capabilities"`
	Freshness    string   `json:"freshness"`
}

// Engines is the engine catalog (docs/FIREWALL-ENGINES.md).
var Engines = []Engine{
	{agentprotocol.EngineNftables, "nftables", 1, true, []string{agentprotocol.CapDetect, agentprotocol.CapReadState, agentprotocol.CapReadLogs}, "live"},
	{agentprotocol.EngineUFW, "UFW", 1, true, []string{agentprotocol.CapDetect, agentprotocol.CapReadState, agentprotocol.CapReadLogs}, "live"},
	{agentprotocol.EngineIptables, "iptables", 1, true, []string{agentprotocol.CapDetect, agentprotocol.CapReadState, agentprotocol.CapReadLogs}, "live"},
	{agentprotocol.EngineIp6tables, "ip6tables", 1, true, []string{agentprotocol.CapDetect, agentprotocol.CapReadState}, "live"},
	{agentprotocol.EngineFirewalld, "firewalld", 1, true, []string{agentprotocol.CapDetect, agentprotocol.CapReadState}, "live"},
	{agentprotocol.EngineDocker, "Docker chains", 1, true, []string{agentprotocol.CapDetect, agentprotocol.CapReadState}, "live"},
	{agentprotocol.EngineFail2ban, "Fail2ban", 1, true, []string{agentprotocol.CapDetect, agentprotocol.CapReadBans}, "every 5 minutes (Fail2ban module)"},
	{agentprotocol.EngineCrowdSec, "CrowdSec", 1, true, []string{agentprotocol.CapDetect, agentprotocol.CapReadBans}, "as the CrowdSec integration reports"},
	{agentprotocol.EngineProxmox, "Proxmox VE firewall", 1, true, []string{agentprotocol.CapDetect, agentprotocol.CapReadState, agentprotocol.CapReadLogs}, "live"},
	{"csf", "CSF/LFD", 1, false, []string{}, ""},
	{"apf", "APF/BFD", 1, false, []string{}, ""},
	{"sshguard", "sshguard", 1, false, []string{}, ""},
	{"opnsense", "OPNsense", 2, false, []string{}, ""},
	{"pfsense", "pfSense", 2, false, []string{}, ""},
	{"routeros", "MikroTik RouterOS", 2, false, []string{}, ""},
	{"openwrt", "OpenWrt", 2, false, []string{}, ""},
	{"pf", "pf", 2, false, []string{}, ""},
	{"windows", "Windows Defender Firewall", 2, false, []string{}, ""},
	{"cloud", "Cloud firewalls", 2, false, []string{}, ""},
	{"traefik", "Traefik access logs", 2, true, []string{agentprotocol.CapDetect, agentprotocol.CapReadLogs}, "live"},
	{"pangolin", "Pangolin (its Traefik)", 2, true, []string{agentprotocol.CapDetect, agentprotocol.CapReadLogs}, "live"},
	{"cloudflare", "Cloudflare", 2, true, []string{agentprotocol.CapReadState, agentprotocol.CapReadLogs}, "every 5 minutes by default (Cloudflare's API limits)"},
	{"syslog", "Syslog, CEF and JSON log input", 3, false, []string{}, ""},
}

func (m *Module) engines(w http.ResponseWriter, r *http.Request) {
	platform.JSON(w, 200, Engines)
}

// SettingsView is the settings with the GeoIP databases' state.
type SettingsView struct {
	Settings
	GeoIPDatabases []GeoStatus `json:"geoipDatabases"`
}
