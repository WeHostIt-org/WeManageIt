package uptime

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// Tag is a label monitors share, with a colour.
type Tag struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	// Monitors counts the monitors carrying it.
	Monitors int `json:"monitors"`
}

func (m *Module) tags(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT t.id::text,t.name,t.color,count(DISTINCT mt.monitor_id) FROM uptime_tags t
 LEFT JOIN uptime_monitor_tags mt ON mt.tag_id=t.id GROUP BY t.id ORDER BY t.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load tags")
		return
	}
	defer rows.Close()
	out := []Tag{}
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.ID, &t.Name, &t.Color, &t.Monitors); err != nil {
			platform.Error(w, 500, "Could not load tags")
			return
		}
		out = append(out, t)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveTag(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Tag
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 60 {
		platform.Error(w, 400, "Name the tag in up to 60 characters")
		return
	}
	if in.Color == "" {
		in.Color = "#00cbea"
	}
	if !colorPattern.MatchString(in.Color) {
		platform.Error(w, 400, "The colour is #rrggbb")
		return
	}
	id := r.PathValue("id")
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO uptime_tags(id,name,color) VALUES($1,$2,$3)`, id, in.Name, in.Color)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = m.DB.Exec(r.Context(), `UPDATE uptime_tags SET name=$2,color=$3 WHERE id::text=$1`, id, in.Name, in.Color)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 404, "Tag not found")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "uptime_tags_name_key") {
			platform.Error(w, 409, "A tag with that name exists")
			return
		}
		platform.Error(w, 500, "Could not save the tag")
		return
	}
	platform.Audit(m.DB, r, "uptime.tag.save", "uptime-tag:"+id, "success")
	platform.JSON(w, 200, Tag{ID: id, Name: in.Name, Color: in.Color})
}

func (m *Module) removeTag(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM uptime_tags WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Tag not found")
		return
	}
	platform.Audit(m.DB, r, "uptime.tag.delete", "uptime-tag:"+r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Proxy is an HTTP or SOCKS proxy HTTP monitors can use. The password is
// never returned.
type Proxy struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Protocol    string `json:"protocol"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	Password    string `json:"password,omitempty"`
	HasPassword bool   `json:"hasPassword"`
	// Default proxies are chosen for new HTTP monitors.
	Default bool `json:"default"`
	// ApplyToAll sets this proxy on every existing HTTP monitor when saved.
	ApplyToAll bool `json:"applyToAll,omitempty"`
	Monitors   int  `json:"monitors"`
	Version    int  `json:"version"`
}

var proxyHost = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}$|^\[?[0-9A-Fa-f:.]+\]?$`)

func (m *Module) proxies(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT p.id::text,p.name,p.protocol,p.host,p.port,p.username,p.password<>'',p.is_default,p.version,
 (SELECT count(*) FROM uptime_monitors WHERE proxy_id=p.id) FROM uptime_proxies p ORDER BY p.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load proxies")
		return
	}
	defer rows.Close()
	out := []Proxy{}
	for rows.Next() {
		var p Proxy
		if err := rows.Scan(&p.ID, &p.Name, &p.Protocol, &p.Host, &p.Port, &p.Username, &p.HasPassword, &p.Default, &p.Version, &p.Monitors); err != nil {
			platform.Error(w, 500, "Could not load proxies")
			return
		}
		out = append(out, p)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveProxy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Proxy
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.Host = strings.TrimSpace(in.Name), strings.TrimSpace(in.Host)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 60:
		platform.Error(w, 400, "Name the proxy in up to 60 characters")
		return
	case !slices.Contains([]string{"http", "https", "socks4", "socks5", "socks5h"}, in.Protocol):
		platform.Error(w, 400, "The protocol is http, https, socks4, socks5 or socks5h")
		return
	case !proxyHost.MatchString(in.Host):
		platform.Error(w, 400, "Give the proxy's host name or address")
		return
	case in.Port < 1 || in.Port > 65535:
		platform.Error(w, 400, "The port is 1 to 65535")
		return
	case utf8.RuneCountInString(in.Username) > 200 || len(in.Password) > 1000:
		platform.Error(w, 400, "The user name or password is too long")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the proxy")
		return
	}
	defer tx.Rollback(ctx)
	id := r.PathValue("id")
	sealed := ""
	if in.Password != "" {
		sealed = m.Vault.Seal(in.Password)
	}
	if in.Default {
		if _, err := tx.Exec(ctx, `UPDATE uptime_proxies SET is_default=false`); err != nil {
			platform.Error(w, 500, "Could not save the proxy")
			return
		}
	}
	if id == "" {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO uptime_proxies(id,name,protocol,host,port,username,password,is_default) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			id, in.Name, in.Protocol, in.Host, in.Port, in.Username, sealed, in.Default)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = tx.Exec(ctx, `UPDATE uptime_proxies SET name=$2,protocol=$3,host=$4,port=$5,username=$6,password=CASE WHEN $7='' THEN password ELSE $7 END,
 is_default=$8,version=version+1 WHERE id::text=$1 AND version=$9`, id, in.Name, in.Protocol, in.Host, in.Port, in.Username, sealed, in.Default, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "This proxy changed or was deleted since you opened it; reload and try again")
			return
		}
	}
	var affected []string
	if err == nil && in.ApplyToAll {
		rows, qerr := tx.Query(ctx, `UPDATE uptime_monitors SET proxy_id=$1,version=version+1,updated_at=now() WHERE type IN ('http','keyword','json-query') RETURNING id::text`, id)
		if qerr == nil {
			for rows.Next() {
				var mid string
				_ = rows.Scan(&mid)
				affected = append(affected, mid)
			}
			rows.Close()
		}
		err = qerr
	}
	if err == nil {
		in.Password = ""
		err = platform.AuditTx(ctx, tx, r, "uptime.proxy.save", "uptime-proxy:"+id, "success", nil, in)
	}
	if err != nil {
		if strings.Contains(err.Error(), "uptime_proxies_name_key") {
			platform.Error(w, 409, "A proxy with that name exists")
			return
		}
		platform.Error(w, 500, "Could not save the proxy")
		return
	}
	if tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the proxy")
		return
	}
	// Monitors using it pick up the change.
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM uptime_monitors WHERE proxy_id::text=$1`, id)
	if err == nil {
		for rows.Next() {
			var mid string
			if rows.Scan(&mid) == nil {
				affected = append(affected, mid)
			}
		}
		rows.Close()
	}
	for _, mid := range affected {
		m.sched.reload(mid)
	}
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) removeProxy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	rows, _ := m.DB.Query(r.Context(), `SELECT id::text FROM uptime_monitors WHERE proxy_id::text=$1`, id)
	var affected []string
	if rows != nil {
		for rows.Next() {
			var mid string
			if rows.Scan(&mid) == nil {
				affected = append(affected, mid)
			}
		}
		rows.Close()
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM uptime_proxies WHERE id::text=$1`, id)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Proxy not found")
		return
	}
	platform.Audit(m.DB, r, "uptime.proxy.delete", "uptime-proxy:"+id, "success")
	for _, mid := range affected {
		m.sched.reload(mid)
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Settings are the Status workspace's settings.
type Settings struct {
	// RetentionDays keeps raw beats 1–365 days; statistics are kept for 26
	// hours (minutes), 92 days (hours) and 5 years (days).
	RetentionDays int `json:"retentionDays"`
	// CertDays are the days before expiry a certificate warning is sent.
	CertDays []int `json:"certDays"`
	// Concurrency is how many checks run at once (8–4096).
	Concurrency int `json:"concurrency"`
	// Chromium is the browser real-browser checks start; empty uses
	// UPTIME_CHROMIUM or none.
	Chromium string `json:"chromium"`
	// DeadmanURL is requested every DeadmanSeconds while Core schedules
	// checks (healthchecks.io, an Uptime Kuma push URL…). It is write-only:
	// HasDeadman says whether one is set, and ClearDeadman removes it.
	DeadmanURL     string     `json:"deadmanUrl,omitempty"`
	HasDeadman     bool       `json:"hasDeadman"`
	ClearDeadman   bool       `json:"clearDeadman,omitempty"`
	DeadmanSeconds int        `json:"deadmanSeconds"`
	DeadmanAt      *time.Time `json:"deadmanAt"`
	DeadmanError   string     `json:"deadmanError"`
	// BaseDomain serves every published page at <slug>.<BaseDomain> as
	// well; empty serves none. BaseTLS is those names' certificate mode
	// (acme, internal or proxy).
	BaseDomain string `json:"baseDomain"`
	BaseTLS    string `json:"baseTls"`
	// DomainTargets are the addresses or host names status domains should
	// point at (up to 10); empty means the public URL's host.
	DomainTargets []string `json:"domainTargets"`
	// Canaries are what Core checks to tell its own network trouble from
	// services' (gateway, public, host:port or an http(s) URL); nil on
	// save keeps them.
	Canaries []string `json:"canaries"`
	// StaleMinutes (1–10080) is how old the last check may be before a
	// status page says its results may be out of date; 0 or omitted on
	// save keeps it.
	StaleMinutes int `json:"staleMinutes"`
	// JourneyPassedDays and JourneyFailedDays (1–365) are how long the steps
	// of a journey's runs are kept; 0 or omitted on save keeps them.
	JourneyPassedDays int       `json:"journeyPassedDays"`
	JourneyFailedDays int       `json:"journeyFailedDays"`
	Version           int       `json:"version"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

func (m *Module) loadSettings(ctx context.Context) (Settings, error) {
	var s Settings
	var days []int32
	err := m.DB.QueryRow(ctx, `SELECT retention_days,cert_days,concurrency,chromium,deadman_url<>'',deadman_seconds,deadman_at,deadman_error,
 base_domain,base_tls,domain_targets,canaries,stale_minutes,journey_passed_days,journey_failed_days,version,updated_at FROM uptime_settings WHERE id=1`).
		Scan(&s.RetentionDays, &days, &s.Concurrency, &s.Chromium, &s.HasDeadman, &s.DeadmanSeconds, &s.DeadmanAt, &s.DeadmanError,
			&s.BaseDomain, &s.BaseTLS, &s.DomainTargets, &s.Canaries, &s.StaleMinutes, &s.JourneyPassedDays, &s.JourneyFailedDays, &s.Version, &s.UpdatedAt)
	s.CertDays = ints(days)
	if s.DomainTargets == nil {
		s.DomainTargets = []string{}
	}
	if s.Canaries == nil {
		s.Canaries = []string{}
	}
	return s, err
}

func (m *Module) settings(w http.ResponseWriter, r *http.Request) {
	s, err := m.loadSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.RetentionDays < 1 || in.RetentionDays > 365 {
		platform.Error(w, 400, "Keep beats 1 to 365 days")
		return
	}
	if in.Concurrency < 8 || in.Concurrency > 4096 {
		platform.Error(w, 400, "Run 8 to 4096 checks at once")
		return
	}
	if len(in.CertDays) > 10 {
		platform.Error(w, 400, "Use up to 10 warning days")
		return
	}
	for _, d := range in.CertDays {
		if d < 1 || d > 365 {
			platform.Error(w, 400, "Warn 1 to 365 days before a certificate expires")
			return
		}
	}
	slices.Sort(in.CertDays)
	in.CertDays = slices.Compact(in.CertDays)
	if in.CertDays == nil {
		in.CertDays = []int{}
	}
	in.Chromium = strings.TrimSpace(in.Chromium)
	if in.Chromium != "" && !strings.HasPrefix(in.Chromium, "/") && !(len(in.Chromium) > 2 && in.Chromium[1] == ':') {
		platform.Error(w, 400, "Give the browser's absolute path")
		return
	}
	// The setting starts a program as Core: only a known browser, or the
	// one the environment names (UPTIME_CHROMIUM).
	if !probe.ChromiumAllowed(in.Chromium) {
		platform.Error(w, 400, "Use a standard Chromium or Chrome path such as /usr/bin/chromium, or set UPTIME_CHROMIUM in Core's environment")
		return
	}
	if in.DeadmanSeconds == 0 {
		in.DeadmanSeconds = 60
	}
	if in.DeadmanSeconds < 30 || in.DeadmanSeconds > 3600 {
		platform.Error(w, 400, "Request the dead-man's switch every 30 to 3600 seconds")
		return
	}
	if err := cleanDomainSettings(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.StaleMinutes < 0 || in.StaleMinutes > 10080 {
		platform.Error(w, 400, "Mark status pages as out of date after 1 to 10080 minutes")
		return
	}
	if in.JourneyPassedDays < 0 || in.JourneyPassedDays > 365 || in.JourneyFailedDays < 0 || in.JourneyFailedDays > 365 {
		platform.Error(w, 400, "Keep the runs of journeys 1 to 365 days")
		return
	}
	if len(in.Canaries) > 10 {
		platform.Error(w, 400, "Use up to 10 canaries")
		return
	}
	for i, c := range in.Canaries {
		in.Canaries[i] = strings.TrimSpace(c)
		if err := validCanary(in.Canaries[i]); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	sealed := ""
	if in.DeadmanURL != "" {
		if u, err := url.Parse(in.DeadmanURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(in.DeadmanURL) > 2048 {
			platform.Error(w, 400, "The dead-man's switch is an http or https URL")
			return
		}
		sealed = m.Vault.Seal(in.DeadmanURL)
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save settings")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE uptime_settings SET retention_days=$1,cert_days=$2,concurrency=$3,chromium=$4,deadman_seconds=$6,
 deadman_url=CASE WHEN $7 THEN '' WHEN $8<>'' THEN $8 ELSE deadman_url END,base_domain=$9,base_tls=$10,domain_targets=$11,
 canaries=COALESCE($12,canaries),stale_minutes=COALESCE(NULLIF($13::integer,0),stale_minutes),
 journey_passed_days=COALESCE(NULLIF($14::integer,0),journey_passed_days),journey_failed_days=COALESCE(NULLIF($15::integer,0),journey_failed_days),version=version+1,updated_at=now() WHERE id=1 AND version=$5`,
		in.RetentionDays, in.CertDays, in.Concurrency, in.Chromium, in.Version, in.DeadmanSeconds, in.ClearDeadman, sealed,
		in.BaseDomain, in.BaseTLS, in.DomainTargets, in.Canaries, in.StaleMinutes, in.JourneyPassedDays, in.JourneyFailedDays)
	if err == nil && tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The settings changed since you opened them; reload and try again")
		return
	}
	if err == nil {
		audit := in
		audit.DeadmanURL = ""
		err = platform.AuditTx(ctx, tx, r, "uptime.settings", "uptime-settings", "success", nil, audit)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save settings")
		return
	}
	if in.Chromium != "" {
		m.Env.Chromium = in.Chromium
	}
	m.domainsChanged(ctx)
	s, _ := m.loadSettings(ctx)
	platform.JSON(w, 200, s)
}

// pushLimiter allows 10 pushes a second per token.
var pushLimiter = struct {
	sync.Mutex
	seen map[string][]time.Time
}{seen: map[string][]time.Time{}}

func pushAllowed(digest string, now time.Time) bool {
	pushLimiter.Lock()
	defer pushLimiter.Unlock()
	if len(pushLimiter.seen) > 100000 {
		pushLimiter.seen = map[string][]time.Time{}
	}
	recent := pushLimiter.seen[digest][:0]
	for _, t := range pushLimiter.seen[digest] {
		if now.Sub(t) < time.Second {
			recent = append(recent, t)
		}
	}
	if len(recent) >= 10 {
		pushLimiter.seen[digest] = recent
		return false
	}
	pushLimiter.seen[digest] = append(recent, now)
	return true
}

// Failed push lookups per client network: at most pushMisses within
// pushMissWindow, so push tokens cannot be guessed at speed.
const (
	pushMisses     = 30
	pushMissWindow = 10 * time.Minute
)

var pushMissLimiter = struct {
	sync.Mutex
	seen map[string][]time.Time
}{seen: map[string][]time.Time{}}

// pushClient keys a client for the miss limiter: its IPv4 address or its
// IPv6 /64.
func pushClient(r *http.Request) string {
	addr := platform.ClientAddress(r)
	ip := net.ParseIP(addr)
	if ip == nil || ip.To4() != nil {
		return addr
	}
	return ip.Mask(net.CIDRMask(64, 128)).String()
}

// pushBlocked says whether a client failed too many lookups recently.
func pushBlocked(client string, now time.Time) bool {
	pushMissLimiter.Lock()
	defer pushMissLimiter.Unlock()
	recent := pushMissLimiter.seen[client][:0]
	for _, t := range pushMissLimiter.seen[client] {
		if now.Sub(t) < pushMissWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) == 0 {
		delete(pushMissLimiter.seen, client)
	} else {
		pushMissLimiter.seen[client] = recent
	}
	return len(recent) >= pushMisses
}

// pushMissed records a failed lookup.
func pushMissed(client string, now time.Time) {
	pushMissLimiter.Lock()
	defer pushMissLimiter.Unlock()
	if len(pushMissLimiter.seen) > 100000 {
		pushMissLimiter.seen = map[string][]time.Time{}
	}
	pushMissLimiter.seen[client] = append(pushMissLimiter.seen[client], now)
}

// push records a beat from the service: Uptime Kuma's push URL, with
// status (up or down), msg and ping (milliseconds).
func (m *Module) push(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	w.Header().Set("Cache-Control", "no-store")
	client, now := pushClient(r), m.now()
	if pushBlocked(client, now) {
		platform.JSON(w, 429, map[string]any{"ok": false, "msg": "Too many requests"})
		return
	}
	if len(token) < 8 || len(token) > 64 {
		pushMissed(client, now)
		platform.JSON(w, 404, map[string]any{"ok": false, "msg": "Monitor not found or not active."})
		return
	}
	digest := tokenDigest(token)
	if !pushAllowed(digest, now) {
		platform.JSON(w, 429, map[string]any{"ok": false, "msg": "Too many requests"})
		return
	}
	var id string
	var active bool
	if err := m.DB.QueryRow(r.Context(), `SELECT id::text,active FROM uptime_monitors WHERE push_token_digest=$1 AND type='push'`, digest).Scan(&id, &active); err != nil || !active {
		if err != nil {
			pushMissed(client, now)
		}
		platform.JSON(w, 404, map[string]any{"ok": false, "msg": "Monitor not found or not active."})
		return
	}
	q := r.URL.Query()
	status := Up
	if q.Get("status") == "down" {
		status = Down
	}
	msg := q.Get("msg")
	if msg == "" {
		msg = "OK"
	}
	var latency *int
	if p, err := strconv.ParseFloat(q.Get("ping"), 64); err == nil && p >= 0 && p < 1e9 {
		v := int(p)
		latency = &v
	}
	m.sched.recordPush(id, status, latency, truncate(msg, 500))
	platform.JSON(w, 200, map[string]any{"ok": true})
}

// recordPush applies a push: it counts as the push the scheduler waits for.
func (s *scheduler) recordPush(id string, status int, latency *int, message string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.mu.Lock()
	l := s.mons[id]
	s.mu.Unlock()
	if l == nil {
		var err error
		if l, err = s.read(ctx, id); err != nil {
			return
		}
		l.index = -1
		s.mu.Lock()
		if cur := s.mons[id]; cur != nil {
			l = cur
		} else {
			s.mons[id] = l
		}
		s.mu.Unlock()
	}
	now := s.m.now()
	s.mu.Lock()
	l.lastPush = now
	if l.index >= 0 {
		l.next = now.Add(l.interval)
		heapFix(s, l)
	}
	s.mu.Unlock()
	if s.inMaintenance(ctx, id, now) {
		s.apply(ctx, id, Maintenance, latency, "Under maintenance", nil, "push")
		return
	}
	s.applyResult(ctx, id, status, latency, probe.Result{Up: status == Up, Message: message}, "push")
}

// ContainerState reads a container's state from Docker's list rows (what
// containers.Module.List returns), by name or ID.
func ContainerState(rows []map[string]any, container string) probe.ContainerState {
	want := strings.TrimPrefix(container, "/")
	for _, row := range rows {
		id, _ := row["Id"].(string)
		match := id != "" && len(want) >= 12 && strings.HasPrefix(id, want)
		if names, ok := row["Names"].([]any); ok {
			for _, n := range names {
				if s, _ := n.(string); strings.TrimPrefix(s, "/") == want {
					match = true
				}
			}
		}
		if !match {
			continue
		}
		st := probe.ContainerState{Exists: true}
		st.State, _ = row["State"].(string)
		status, _ := row["Status"].(string)
		switch {
		case strings.Contains(status, "(healthy)"):
			st.Health = "healthy"
		case strings.Contains(status, "(unhealthy)"):
			st.Health = "unhealthy"
		case strings.Contains(status, "(health: starting)"):
			st.Health = "starting"
		}
		if code := exitCode.FindStringSubmatch(status); code != nil {
			st.ExitCode, _ = strconv.Atoi(code[1])
		}
		return st
	}
	return probe.ContainerState{}
}

var exitCode = regexp.MustCompile(`^Exited \((-?\d+)\)`)
