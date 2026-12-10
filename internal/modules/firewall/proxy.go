package firewall

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/metrics"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// CollectRight lets its holder choose, on Servers they may change, what
// Firewall Management collects there: proxy access logs, traffic and the
// names in DNS answers.
const CollectRight = "firewall.collect"

// Collect is a Server's collection choices (fw_collect). Proxy logs are on
// until turned off; traffic is off until turned on.
type Collect struct {
	EnvironmentID string `json:"environmentId"`
	ProxyLog      bool   `json:"proxyLog"`
	// ProxyPath is an access log file on the host, or empty for the usual
	// places and a running Traefik container.
	ProxyPath string `json:"proxyPath"`
	Traffic   bool   `json:"traffic"`
	// TrafficSeconds is how often the agent samples connections (5–60).
	TrafficSeconds int `json:"trafficSeconds"`
	// TrafficDNS has the agent note the names in DNS answers the host
	// receives, so addresses carry the names that were looked up. Off by
	// default.
	TrafficDNS bool `json:"trafficDns"`
	// IDS reads the Suricata and Zeek add-ons' logs (on by default; a
	// Server without them is asked every ten minutes). IDSFlows takes the
	// Server's traffic from Suricata's flow records instead of the agent's
	// sampler (one traffic source per Server). IDSPackets keeps the packet
	// that raised each alert (off by default; kept PacketDays).
	IDS        bool       `json:"ids"`
	IDSFlows   bool       `json:"idsFlows"`
	IDSPackets bool       `json:"idsPackets"`
	Version    int        `json:"version"`
	UpdatedAt  *time.Time `json:"updatedAt,omitempty"`
	UpdatedBy  string     `json:"updatedBy,omitempty"`
}

func defaultCollect(env string) Collect {
	return Collect{EnvironmentID: env, ProxyLog: true, TrafficSeconds: 15, IDS: true}
}

func (c Collect) validate() error {
	switch {
	case c.ProxyPath != "" && !agentprotocol.ValidProxyLogPath(c.ProxyPath):
		return errors.New("The access log is a file below /var/log, /opt or /srv ending in .log or .json, in letters, digits and . _ - /")
	case c.TrafficSeconds < 5 || c.TrafficSeconds > 60:
		return errors.New("Traffic is sampled every 5–60 seconds")
	case c.Traffic && c.IDSFlows:
		return errors.New("A Server's traffic comes from the agent's sampler or from Suricata's flow records, not both")
	case c.IDSFlows && !c.IDS:
		return errors.New("Suricata's flow records need intrusion detection logs collected")
	}
	return nil
}

func (m *Module) readCollect(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, env string) (Collect, error) {
	c := defaultCollect(env)
	err := q.QueryRow(ctx, `SELECT proxy_log,proxy_path,traffic,traffic_seconds,traffic_dns,ids,ids_flows,ids_packets,version,updated_at,updated_by FROM fw_collect WHERE environment_id::text=$1`, env).
		Scan(&c.ProxyLog, &c.ProxyPath, &c.Traffic, &c.TrafficSeconds, &c.TrafficDNS, &c.IDS, &c.IDSFlows, &c.IDSPackets, &c.Version, &c.UpdatedAt, &c.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	return c, err
}

// mayCollect reports whether a person may change what is collected on a
// Server: administrators, and holders of CollectRight. The route also
// needs write access to the Server (the right's Applies To).
func (m *Module) mayCollect(ctx context.Context, u platform.User) bool {
	return u.Role == "admin" || (m.HasRight != nil && m.HasRight(ctx, u.ID, CollectRight))
}

func (m *Module) getCollect(w http.ResponseWriter, r *http.Request) {
	if env := r.PathValue("id"); !uuidLike(env) || !m.visibleTo(r.Context(), platform.CurrentUser(r))(env) {
		platform.Error(w, 404, "Server not found")
		return
	}
	c, err := m.readCollect(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not read what is collected on this Server")
		return
	}
	platform.JSON(w, 200, c)
}

// saveCollect changes a Server's collection choices: audited, refused when
// someone else changed them since they were read.
func (m *Module) saveCollect(w http.ResponseWriter, r *http.Request) {
	ctx, u, env := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !m.mayCollect(ctx, u) {
		platform.Error(w, 403, "Choosing what is collected on a Server needs the Firewall Data Collection right")
		return
	}
	var in Collect
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid collection settings")
		return
	}
	if !uuidLike(env) || !m.visibleTo(ctx, u)(env) {
		platform.Error(w, 404, "Server not found")
		return
	}
	if !m.canWrite(ctx, u, env) {
		platform.Error(w, 403, "Choosing what is collected on a Server needs write access to it")
		return
	}
	in.EnvironmentID = env
	in.ProxyPath = strings.TrimSpace(in.ProxyPath)
	if in.TrafficSeconds == 0 {
		in.TrafficSeconds = 15
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if _, err := m.targetOf(ctx, env); err != nil {
		platform.Error(w, 409, errNoServer.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.firewall.collect:' || $1))`, env); err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	before, err := m.readCollect(ctx, tx, env)
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "What is collected on this Server changed since you opened it; reload and try again")
		return
	}
	in.Version++
	in.UpdatedBy = u.Username
	now := m.now().UTC()
	in.UpdatedAt = &now
	if _, err = tx.Exec(ctx, `INSERT INTO fw_collect(environment_id,proxy_log,proxy_path,traffic,traffic_seconds,traffic_dns,version,updated_at,updated_by,ids,ids_flows,ids_packets) VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
 ON CONFLICT(environment_id) DO UPDATE SET proxy_log=EXCLUDED.proxy_log,proxy_path=EXCLUDED.proxy_path,traffic=EXCLUDED.traffic,traffic_seconds=EXCLUDED.traffic_seconds,
 traffic_dns=EXCLUDED.traffic_dns,ids=EXCLUDED.ids,ids_flows=EXCLUDED.ids_flows,ids_packets=EXCLUDED.ids_packets,version=EXCLUDED.version,updated_at=EXCLUDED.updated_at,updated_by=EXCLUDED.updated_by`,
		env, in.ProxyLog, in.ProxyPath, in.Traffic, in.TrafficSeconds, in.TrafficDNS, in.Version, now, in.UpdatedBy, in.IDS, in.IDSFlows, in.IDSPackets); err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	if before.ProxyPath != in.ProxyPath {
		// Another file: start it at its end.
		if _, err = tx.Exec(ctx, `UPDATE fw_proxy_hosts SET cursor='' WHERE environment_id::text=$1`, env); err != nil {
			platform.Error(w, 500, "Could not save")
			return
		}
	}
	if err = platform.AuditTx(ctx, tx, r, "firewall.collect", env, "success", before, in); err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	if err = live.Publish(ctx, tx, "/firewall"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	platform.JSON(w, 200, in)
}

// proxyOn is the SQL condition for Servers whose proxy logs are read.
const proxyOn = `COALESCE((SELECT c.proxy_log FROM fw_collect c WHERE c.environment_id::text=t.id),true)`

// readProxyDue reads the access logs of Servers not read for the
// background interval. A Server without a proxy, or whose agent is too
// old, is asked again after ten minutes.
func (m *Module) readProxyDue(ctx context.Context) {
	if m.ProxyLog == nil {
		return
	}
	s, err := m.Settings(ctx)
	if err != nil || (!s.SourceOn("traefik") && !s.SourceOn("pangolin")) {
		return
	}
	now := m.now()
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.name,t.agent FROM (`+eligible+`) t(id,name,agent)
 LEFT JOIN fw_proxy_hosts p ON p.environment_id::text=t.id
 WHERE `+proxyOn+` AND (p.checked_at IS NULL OR (p.state IN ('ok','error') AND p.checked_at < $1) OR p.checked_at < $2)
 ORDER BY p.checked_at NULLS FIRST LIMIT 200`,
		now.Add(-time.Duration(s.BackgroundSeconds)*time.Second+5*time.Second), now.Add(-10*time.Minute))
	if err != nil {
		return
	}
	var due []target
	for rows.Next() {
		var t target
		if rows.Scan(&t.ID, &t.Name, &t.Agent) == nil {
			due = append(due, t)
		}
	}
	rows.Close()
	done := make(chan struct{}, len(due))
	for _, t := range due {
		go func(t target) {
			defer func() { done <- struct{}{} }()
			if err := m.readProxy(ctx, t); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Firewall: reading a proxy log failed", "server_id", t.ID, "server", t.Name, "error", err)
			}
		}(t)
	}
	for range due {
		<-done
	}
}

// readProxy reads one Server's access log and keeps its counts and
// refused requests.
func (m *Module) readProxy(ctx context.Context, t target) error {
	if _, busy := m.reading.LoadOrStore("proxy:"+t.ID, true); busy {
		return nil
	}
	defer m.reading.Delete("proxy:" + t.ID)
	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-ctx.Done():
		return ctx.Err()
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return err
	}
	c, err := m.readCollect(ctx, m.DB, t.ID)
	if err != nil {
		return err
	}
	var cursor string
	_ = m.DB.QueryRow(ctx, `SELECT cursor FROM fw_proxy_hosts WHERE environment_id::text=$1`, t.ID).Scan(&cursor)
	rctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	res, err := m.ProxyLog(rctx, t.Agent, agentprotocol.ProxyLogRequest{Cursor: cursor, Path: c.ProxyPath, MaxEvents: 500})
	if err != nil {
		res = agentprotocol.ProxyLog{State: agentprotocol.ProxyError, Message: err.Error()}
		if strings.Contains(err.Error(), "predates") || strings.Contains(err.Error(), "Unknown agent operation") {
			res.State, res.Message = agentprotocol.ProxyUnavailable, "This Server's agent predates proxy log reads; upgrade it"
		}
	}
	return m.applyProxy(ctx, t, s, res)
}

// proxySource is the event source of a Server's proxy.
func proxySource(res agentprotocol.ProxyLog) string {
	if res.Pangolin {
		return "pangolin"
	}
	return "traefik"
}

// applyProxy keeps what a proxy log read returned.
func (m *Module) applyProxy(ctx context.Context, t target, s Settings, res agentprotocol.ProxyLog) error {
	now := m.now().UTC()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if res.State != agentprotocol.ProxyOK {
		if _, err = tx.Exec(ctx, `INSERT INTO fw_proxy_hosts(environment_id,state,message,checked_at) VALUES($1::uuid,$2,$3,$4)
 ON CONFLICT(environment_id) DO UPDATE SET state=EXCLUDED.state,message=EXCLUDED.message,checked_at=EXCLUDED.checked_at`, t.ID, res.State, clip(res.Message, 500), now); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	source := proxySource(res)
	if _, err = tx.Exec(ctx, `INSERT INTO fw_proxy_hosts(environment_id,state,message,source,format,pangolin,cursor,lines,unparsed,dropped,checked_at,ok_at)
 VALUES($1::uuid,'ok','',$2,$3,$4,$5,$6,$7,$8,$9,$9)
 ON CONFLICT(environment_id) DO UPDATE SET state='ok',message='',source=EXCLUDED.source,format=CASE WHEN EXCLUDED.format<>'' THEN EXCLUDED.format ELSE fw_proxy_hosts.format END,
 pangolin=EXCLUDED.pangolin,cursor=EXCLUDED.cursor,lines=fw_proxy_hosts.lines+EXCLUDED.lines,unparsed=fw_proxy_hosts.unparsed+EXCLUDED.unparsed,
 dropped=fw_proxy_hosts.dropped+EXCLUDED.dropped,checked_at=EXCLUDED.checked_at,ok_at=EXCLUDED.ok_at`,
		t.ID, clip(res.Source, 300), res.Format, res.Pangolin, clip(res.Cursor, 500), res.Lines, res.Unparsed, res.Dropped, now); err != nil {
		return err
	}
	if !s.SourceOn(source) {
		// Turned off: the cursor moves on, nothing is kept.
		return tx.Commit(ctx)
	}
	for _, mn := range res.Minutes {
		if _, err = tx.Exec(ctx, `INSERT INTO fw_proxy_minutes(environment_id,minute,router,requests,s2xx,s3xx,s4xx,s5xx,denied,auth_failed,rate_limited,bytes,duration_ms)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
 ON CONFLICT(environment_id,minute,router) DO UPDATE SET requests=fw_proxy_minutes.requests+EXCLUDED.requests,s2xx=fw_proxy_minutes.s2xx+EXCLUDED.s2xx,
 s3xx=fw_proxy_minutes.s3xx+EXCLUDED.s3xx,s4xx=fw_proxy_minutes.s4xx+EXCLUDED.s4xx,s5xx=fw_proxy_minutes.s5xx+EXCLUDED.s5xx,denied=fw_proxy_minutes.denied+EXCLUDED.denied,
 auth_failed=fw_proxy_minutes.auth_failed+EXCLUDED.auth_failed,rate_limited=fw_proxy_minutes.rate_limited+EXCLUDED.rate_limited,
 bytes=fw_proxy_minutes.bytes+EXCLUDED.bytes,duration_ms=fw_proxy_minutes.duration_ms+EXCLUDED.duration_ms`,
			t.ID, mn.Minute.UTC().Truncate(time.Minute), clip(mn.Router, 200), mn.Requests, mn.S2xx, mn.S3xx, mn.S4xx, mn.S5xx, mn.Denied, mn.AuthFailed, mn.RateLimited, mn.Bytes, mn.DurationMs); err != nil {
			return err
		}
	}
	for _, tp := range res.Top {
		if tp.Kind != "path" && tp.Kind != "agent" && tp.Kind != "client" || tp.Key == "" {
			continue
		}
		key := clip(tp.Key, 200)
		if tp.Kind == "path" {
			key = clip(stripQuery(tp.Key), 200)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO fw_proxy_top(environment_id,minute,kind,key,n) VALUES($1::uuid,$2,$3,$4,$5)
 ON CONFLICT(environment_id,minute,kind,key) DO UPDATE SET n=fw_proxy_top.n+EXCLUDED.n`, t.ID, tp.Minute.UTC().Truncate(time.Minute), tp.Kind, key, tp.Count); err != nil {
			return err
		}
	}
	events := make([]Event, 0, len(res.Events))
	for _, e := range res.Events {
		// The reference keeps a request read twice (a cursor lost or
		// reset) from being kept twice.
		ref := "px:" + t.ID + ":" + strconv.FormatInt(e.At.UnixNano(), 36) + ":" + clip(e.Client, 45) + ":" + strconv.Itoa(e.Status) + ":" + clip(stripQuery(e.Path), 80)
		events = append(events, Event{At: e.At, Action: e.Kind, SrcIP: e.Client, Proto: "http", Rule: e.Router, EnvironmentID: t.ID,
			Host: e.Host, Method: e.Method, Path: e.Path, Status: e.Status, UserAgent: e.UserAgent, Weight: 1, Ref: ref})
	}
	if res.Dropped > 0 && len(events) > 0 {
		w := (res.Dropped + len(events) + len(events) - 1) / len(events)
		for i := range events {
			events[i].Weight = w
		}
	}
	if len(events) > 0 {
		if _, err = m.write(ctx, tx, s, source, events); err != nil {
			return err
		}
	}
	if len(res.Minutes) > 0 || len(events) > 0 {
		if err = live.Publish(ctx, tx, "/firewall"); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// pruneCounts removes per-minute proxy counts older than CountDays.
func (m *Module) pruneCounts(ctx context.Context, s Settings) error {
	cut := m.now().Add(-time.Duration(s.CountDays) * 24 * time.Hour)
	if _, err := m.DB.Exec(ctx, `DELETE FROM fw_proxy_minutes WHERE minute < $1`, cut); err != nil {
		return err
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM fw_proxy_top WHERE minute < $1`, cut); err != nil {
		return err
	}
	// Client addresses are kept whole no longer than the full-address
	// period.
	_, err := m.DB.Exec(ctx, `DELETE FROM fw_proxy_top WHERE kind='client' AND minute < $1`, m.now().Add(-time.Duration(s.FullIPDays)*24*time.Hour))
	return err
}

// ProxyHost is one Server's proxy on the Pangolin and Proxy tab.
type ProxyHost struct {
	EnvironmentID string     `json:"environmentId"`
	Name          string     `json:"name"`
	State         string     `json:"state"`
	Message       string     `json:"message"`
	Source        string     `json:"source"`
	Format        string     `json:"format"`
	Pangolin      bool       `json:"pangolin"`
	CheckedAt     *time.Time `json:"checkedAt"`
	OKAt          *time.Time `json:"okAt"`
	StaleReason   string     `json:"staleReason"`
	Collect       Collect    `json:"collect"`
	// MayCollect says whether the person may change Collect.
	MayCollect bool       `json:"mayCollect"`
	Totals     ProxyCount `json:"totals"`
}

// ProxyCount is requests by outcome.
type ProxyCount struct {
	Requests    int64 `json:"requests"`
	S2xx        int64 `json:"s2xx"`
	S3xx        int64 `json:"s3xx"`
	S4xx        int64 `json:"s4xx"`
	S5xx        int64 `json:"s5xx"`
	Denied      int64 `json:"denied"`
	AuthFailed  int64 `json:"authFailed"`
	RateLimited int64 `json:"rateLimited"`
	Bytes       int64 `json:"bytes"`
	// AvgMs is the mean response time in milliseconds.
	AvgMs int64 `json:"avgMs"`
}

// ProxyPoint is a minute or an hour of requests.
type ProxyPoint struct {
	At time.Time `json:"at"`
	ProxyCount
}

// ProxyRouter is a router (a Pangolin resource or Traefik route) with its
// counts and rate.
type ProxyRouter struct {
	Router string `json:"router"`
	Server string `json:"server"`
	ProxyCount
	PerMinute float64 `json:"perMinute"`
}

// KeyCount is a path, user agent or client with how often it was seen.
type KeyCount struct {
	Key   string `json:"key"`
	Count int64  `json:"count"`
	Geo   string `json:"geo,omitempty"`
}

// ProxyView is the Pangolin and Proxy tab.
type ProxyView struct {
	Servers []ProxyHost  `json:"servers"`
	Hours   int          `json:"hours"`
	Totals  ProxyCount   `json:"totals"`
	Series  []ProxyPoint `json:"series"`
	// Step is the series' step: minute or hour.
	Step       string        `json:"step"`
	Routers    []ProxyRouter `json:"routers"`
	TopPaths   []KeyCount    `json:"topPaths"`
	TopAgents  []KeyCount    `json:"topAgents"`
	TopClients []KeyCount    `json:"topClients"`
	// Spikes are warnings about 5xx responses or refused sign-ins well
	// above their usual level, in sentences.
	Spikes      []string  `json:"spikes"`
	Recent      []Event   `json:"recent"`
	Live        LiveInfo  `json:"live"`
	GeneratedAt time.Time `json:"generatedAt"`
}

// proxyStale explains a proxy read older than LiveMax.
func proxyStale(h ProxyHost, s Settings, now time.Time) string {
	switch {
	case h.CheckedAt == nil:
		return "Not read yet"
	case now.Sub(*h.CheckedAt) <= LiveMax:
		return ""
	case h.State == agentprotocol.ProxyNotFound:
		return "No proxy found; looked for again every 10 minutes"
	case h.State != agentprotocol.ProxyOK && h.Message != "":
		return h.Message
	case !s.Live:
		return "Live reads are turned off in the firewall settings; proxies are read every " + strconv.Itoa(s.BackgroundSeconds) + " seconds"
	}
	return "Read in the background every " + strconv.Itoa(s.BackgroundSeconds) + " seconds"
}

const countSums = `COALESCE(sum(requests),0),COALESCE(sum(s2xx),0),COALESCE(sum(s3xx),0),COALESCE(sum(s4xx),0),COALESCE(sum(s5xx),0),
 COALESCE(sum(denied),0),COALESCE(sum(auth_failed),0),COALESCE(sum(rate_limited),0),COALESCE(sum(bytes),0),COALESCE(sum(duration_ms),0)`

func scanCount(scan func(...any) error, extra ...any) (ProxyCount, error) {
	var c ProxyCount
	var dur int64
	args := append(extra, &c.Requests, &c.S2xx, &c.S3xx, &c.S4xx, &c.S5xx, &c.Denied, &c.AuthFailed, &c.RateLimited, &c.Bytes, &dur)
	if err := scan(args...); err != nil {
		return c, err
	}
	if c.Requests > 0 {
		c.AvgMs = dur / c.Requests
	}
	return c, nil
}

func (m *Module) proxyView(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the firewall settings")
		return
	}
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if hours != 24 && hours != 168 {
		hours = 1
	}
	only := r.URL.Query().Get("server")
	now := m.now().UTC()
	v := ProxyView{Servers: []ProxyHost{}, Hours: hours, Series: []ProxyPoint{}, Routers: []ProxyRouter{}, TopPaths: []KeyCount{}, TopAgents: []KeyCount{}, TopClients: []KeyCount{},
		Spikes: []string{}, Recent: []Event{}, GeneratedAt: now, Live: LiveInfo{On: s.Live, MaxAgeSeconds: int(LiveMax / time.Second), BackgroundSeconds: s.BackgroundSeconds}}
	visible := m.visibleTo(ctx, u)
	may := m.mayCollect(ctx, u)
	since := now.Add(-time.Duration(hours) * time.Hour)
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.name,COALESCE(p.state,'unknown'),COALESCE(p.message,''),COALESCE(p.source,''),COALESCE(p.format,''),COALESCE(p.pangolin,false),p.checked_at,p.ok_at
 FROM (`+eligible+`) t(id,name,agent) LEFT JOIN fw_proxy_hosts p ON p.environment_id::text=t.id ORDER BY t.name`)
	if err != nil {
		platform.Error(w, 500, "Could not read the proxies")
		return
	}
	var envs []string
	for rows.Next() {
		var h ProxyHost
		if rows.Scan(&h.EnvironmentID, &h.Name, &h.State, &h.Message, &h.Source, &h.Format, &h.Pangolin, &h.CheckedAt, &h.OKAt) != nil || !visible(h.EnvironmentID) {
			continue
		}
		if only != "" && h.EnvironmentID != only {
			continue
		}
		h.StaleReason = proxyStale(h, s, now)
		h.MayCollect = may
		v.Servers = append(v.Servers, h)
		envs = append(envs, h.EnvironmentID)
	}
	rows.Close()
	for i := range v.Servers {
		v.Servers[i].Collect, _ = m.readCollect(ctx, m.DB, v.Servers[i].EnvironmentID)
		v.Servers[i].Totals, _ = scanCount(m.DB.QueryRow(ctx, `SELECT `+countSums+` FROM fw_proxy_minutes WHERE environment_id::text=$1 AND minute>=$2`, v.Servers[i].EnvironmentID, since).Scan)
	}
	if envs == nil {
		envs = []string{}
	}
	if r.URL.Query().Get("live") == "1" && s.Live && m.ProxyLog != nil {
		max := liveMax(r)
		for _, h := range v.Servers {
			if h.State != agentprotocol.ProxyOK || (h.CheckedAt != nil && now.Sub(*h.CheckedAt) < max) || !h.Collect.ProxyLog {
				continue
			}
			if t, err := m.targetOf(ctx, h.EnvironmentID); err == nil {
				go func(t target) {
					c, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
					defer cancel()
					_ = m.readProxy(c, t)
				}(t)
			}
		}
	}
	v.Totals, _ = scanCount(m.DB.QueryRow(ctx, `SELECT `+countSums+` FROM fw_proxy_minutes WHERE environment_id::text=ANY($1) AND minute>=$2`, envs, since).Scan)
	step := "minute"
	trunc := "minute"
	if hours > 1 {
		step, trunc = "hour", "hour"
	}
	v.Step = step
	by := map[time.Time]ProxyPoint{}
	if rows, err := m.DB.Query(ctx, `SELECT date_trunc('`+trunc+`',minute),`+countSums+` FROM fw_proxy_minutes WHERE environment_id::text=ANY($1) AND minute>=$2 GROUP BY 1`, envs, since); err == nil {
		for rows.Next() {
			var at time.Time
			c, err := scanCount(rows.Scan, &at)
			if err == nil {
				by[at.UTC()] = ProxyPoint{At: at.UTC(), ProxyCount: c}
			}
		}
		rows.Close()
	}
	d := time.Minute
	if step == "hour" {
		d = time.Hour
	}
	for t := since.Truncate(d).Add(d); !t.After(now); t = t.Add(d) {
		p := by[t]
		p.At = t
		v.Series = append(v.Series, p)
	}
	minutes := float64(hours * 60)
	if rows, err := m.DB.Query(ctx, `SELECT p.router,e.name,`+countSums+` FROM fw_proxy_minutes p JOIN environments e ON e.id=p.environment_id
 WHERE p.environment_id::text=ANY($1) AND p.minute>=$2 GROUP BY 1,2 ORDER BY 3 DESC LIMIT 25`, envs, since); err == nil {
		for rows.Next() {
			var pr ProxyRouter
			c, err := scanCount(rows.Scan, &pr.Router, &pr.Server)
			if err == nil {
				pr.ProxyCount, pr.PerMinute = c, float64(c.Requests)/minutes
				if pr.Router == "" {
					pr.Router = "(no router)"
				}
				v.Routers = append(v.Routers, pr)
			}
		}
		rows.Close()
	}
	geo := m.geoLookup()
	top := func(kind string) []KeyCount {
		out := []KeyCount{}
		rows, err := m.DB.Query(ctx, `SELECT key,sum(n) FROM fw_proxy_top WHERE environment_id::text=ANY($1) AND minute>=$2 AND kind=$3 GROUP BY 1 ORDER BY 2 DESC,1 LIMIT 10`, envs, since, kind)
		if err != nil {
			return out
		}
		defer rows.Close()
		for rows.Next() {
			var k KeyCount
			if rows.Scan(&k.Key, &k.Count) == nil {
				if kind == "client" && geo != nil {
					if a, err := netip.ParseAddr(k.Key); err == nil {
						k.Geo, _, _ = geo.lookup(a)
					}
				}
				out = append(out, k)
			}
		}
		return out
	}
	v.TopPaths, v.TopAgents, v.TopClients = top("path"), top("agent"), top("client")
	v.Spikes = m.proxySpikes(ctx, envs, now)
	all := u.Role == "admin" || m.CanRead == nil
	v.Recent, _ = m.queryEvents(ctx, eventFilter{Envs: envs, All: all && only == "", Sources: []string{"traefik", "pangolin"}, Limit: 50})
	platform.JSON(w, 200, v)
}

// Samples are Firewall Management's metrics on Core's /metrics
// (docs/METRICS.md): proxy requests by Server and outcome over the last 5
// minutes.
func (m *Module) Samples(ctx context.Context) []metrics.Sample {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var out []metrics.Sample
	rows, err := m.DB.Query(ctx, `SELECT e.name,`+countSums+` FROM fw_proxy_minutes p JOIN environments e ON e.id=p.environment_id WHERE p.minute>=$1 GROUP BY 1 ORDER BY 1 LIMIT 2000`, m.now().Add(-5*time.Minute))
	if err == nil {
		for rows.Next() {
			var server string
			c, err := scanCount(rows.Scan, &server)
			if err != nil {
				continue
			}
			for _, kv := range []struct {
				class string
				n     int64
			}{{"2xx", c.S2xx}, {"3xx", c.S3xx}, {"4xx", c.S4xx}, {"5xx", c.S5xx}} {
				out = append(out, metrics.Sample{Name: "wmi_proxy_requests_5m", Help: "Proxy requests in the last 5 minutes, by Server and status class.", Labels: []string{"server", server, "class", kv.class}, Value: float64(kv.n)})
			}
			for _, kv := range []struct {
				kind string
				n    int64
			}{{"denied", c.Denied}, {"auth_failed", c.AuthFailed}, {"rate_limited", c.RateLimited}} {
				out = append(out, metrics.Sample{Name: "wmi_proxy_refused_5m", Help: "Proxy requests refused in the last 5 minutes, by Server and kind (403 denied, 401 auth_failed, 429 rate_limited).", Labels: []string{"server", server, "kind", kv.kind}, Value: float64(kv.n)})
			}
			out = append(out, metrics.Sample{Name: "wmi_proxy_response_ms_avg_5m", Help: "Mean proxy response time in milliseconds over the last 5 minutes, by Server.", Labels: []string{"server", server}, Value: float64(c.AvgMs)})
		}
		rows.Close()
	}
	return out
}

// proxySpikes compares the last 15 minutes with the 24 hours before: at
// least 20 server errors or refused sign-ins, and five times the usual
// rate for 15 minutes, is a spike.
func (m *Module) proxySpikes(ctx context.Context, envs []string, now time.Time) []string {
	out := []string{}
	rows, err := m.DB.Query(ctx, `SELECT e.name,
 COALESCE(sum(p.s5xx) FILTER (WHERE p.minute>=$2),0),COALESCE(sum(p.s5xx) FILTER (WHERE p.minute<$2),0),
 COALESCE(sum(p.auth_failed) FILTER (WHERE p.minute>=$2),0),COALESCE(sum(p.auth_failed) FILTER (WHERE p.minute<$2),0)
 FROM fw_proxy_minutes p JOIN environments e ON e.id=p.environment_id WHERE p.environment_id::text=ANY($1) AND p.minute>=$3 GROUP BY 1 ORDER BY 1`,
		envs, now.Add(-15*time.Minute), now.Add(-24*time.Hour-15*time.Minute))
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var e5, e5base, auth, authBase float64
		if rows.Scan(&name, &e5, &e5base, &auth, &authBase) != nil {
			continue
		}
		// The usual level per 15 minutes over the previous 24 hours.
		if e5 >= 20 && e5 >= 5*(e5base/96) {
			out = append(out, name+": "+strconv.Itoa(int(e5))+" server errors (5xx) in the last 15 minutes, well above the usual level")
		}
		if auth >= 20 && auth >= 5*(authBase/96) {
			out = append(out, name+": "+strconv.Itoa(int(auth))+" refused sign-ins (401) in the last 15 minutes, well above the usual level")
		}
	}
	sort.Strings(out)
	return out
}
