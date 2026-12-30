package firewall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// Cloudflare, read-only: each connection's zones (status, plan, security
// level) and their security events from the GraphQL Analytics API's
// firewallEventsAdaptive dataset, as Cloudflare's "Querying firewall
// events" tutorial gives it. The API token needs Zone Read and Analytics
// Read; WeManageIt never changes anything in Cloudflare.

const (
	cloudflareAPI      = "https://api.cloudflare.com/client/v4"
	cloudflarePurpose  = "firewall.cloudflare"
	cloudflareMaxZones = 50
	// cloudflareBatch is the most events read per zone and read.
	cloudflareBatch = 1000
	// cloudflareBackfill is how far back the first read of a zone goes.
	cloudflareBackfill = time.Hour
	// cloudflareMaxAge is the oldest a cursor may be: older events are not
	// asked for (plans keep them for different lengths of time).
	cloudflareMaxAge = 24 * time.Hour
)

// CloudflareConnection is a Cloudflare API token and the zones it reads.
// The token is sealed and never returned.
type CloudflareConnection struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	State     string           `json:"state"`
	Message   string           `json:"message"`
	CheckedAt *time.Time       `json:"checkedAt"`
	OKAt      *time.Time       `json:"okAt"`
	Revision  int              `json:"revision"`
	Zones     []CloudflareZone `json:"zones"`
	// Writes is Allow Changes: WeManageIt may change this connection's
	// zones (FW6). Sync pushes CrowdSec's bans to them.
	Writes bool           `json:"writes"`
	Sync   CloudflareSync `json:"sync"`
}

// CloudflareZone is a zone as last read.
type CloudflareZone struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Status        string     `json:"status"`
	Paused        bool       `json:"paused"`
	Plan          string     `json:"plan"`
	SecurityLevel string     `json:"securityLevel"`
	Events        int64      `json:"events"`
	Message       string     `json:"message"`
	CheckedAt     *time.Time `json:"checkedAt"`
	Cursor        *time.Time `json:"cursor"`
	// Bots and DNS are read once an hour, at AuditedAt.
	Bots      *CloudflareBots     `json:"bots"`
	DNS       *CloudflareDNSAudit `json:"dns"`
	AuditedAt *time.Time          `json:"auditedAt"`
}

// CloudflareInput adds or changes a connection. An empty Token keeps the
// one saved.
type CloudflareInput struct {
	Name     string `json:"name"`
	Token    string `json:"token"`
	Revision int    `json:"revision"`
}

var cfName = regexp.MustCompile(`^[\p{L}\p{N} ._-]{1,80}$`)

func (in *CloudflareInput) check(creating bool) error {
	in.Name, in.Token = strings.TrimSpace(in.Name), strings.TrimSpace(in.Token)
	switch {
	case !cfName.MatchString(in.Name):
		return errors.New("Name the connection in up to 80 letters, digits, spaces and . _ -")
	case creating && in.Token == "":
		return errors.New("Give the API token")
	case len(in.Token) > 300 || strings.ContainsAny(in.Token, " \r\n\t"):
		return errors.New("The API token is a single word of at most 300 characters")
	}
	return nil
}

// cfError is a Cloudflare failure described without the token.
type cfError struct {
	Status  int
	Message string
}

func (e cfError) Error() string {
	switch e.Status {
	case 401, 403:
		return "Cloudflare refused the token (" + strconv.Itoa(e.Status) + "); it needs Zone Read and Analytics Read"
	case 429:
		return "Cloudflare's rate limit was reached; it is asked again later"
	}
	if e.Message != "" {
		return "Cloudflare: " + e.Message
	}
	return "Cloudflare answered " + strconv.Itoa(e.Status)
}

func (m *Module) cfClient() *http.Client {
	if m.Client != nil {
		return m.Client
	}
	return &http.Client{
		Timeout: time.Minute,
		Transport: &http.Transport{
			Proxy: nil,
			// Cloudflare's API is public: private and metadata addresses are
			// refused.
			DialContext:           probe.GuardedDialer(false, 10*time.Second).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 45 * time.Second,
			MaxIdleConnsPerHost:   2,
		},
		// The token never follows a redirect.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (m *Module) cfBase() string {
	if m.CloudflareAPI != "" {
		return m.CloudflareAPI
	}
	return cloudflareAPI
}

// cfCall calls Cloudflare's API with the token and decodes its envelope's
// result into out.
func (m *Module) cfCall(ctx context.Context, token, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, m.cfBase()+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := m.cfClient().Do(req)
	if err != nil {
		return errors.New("Cloudflare could not be reached")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return errors.New("Cloudflare's answer could not be read")
	}
	var env struct {
		Success *bool `json:"success"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
		Data   json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal(raw, &env)
	msg := ""
	if len(env.Errors) > 0 {
		msg = clip(env.Errors[0].Message, 200)
	}
	if resp.StatusCode >= 300 {
		return cfError{Status: resp.StatusCode, Message: msg}
	}
	if (env.Success != nil && !*env.Success) || (env.Data == nil && msg != "") {
		return cfError{Status: resp.StatusCode, Message: msg}
	}
	if out == nil {
		return nil
	}
	payload := env.Result
	if payload == nil {
		payload = env.Data
	}
	if err := json.Unmarshal(payload, out); err != nil {
		return errors.New("Cloudflare answered in a form WeManageIt does not read")
	}
	if env.Data != nil && msg != "" {
		// GraphQL can answer data and errors together.
		return cfError{Status: resp.StatusCode, Message: msg}
	}
	return nil
}

// cfZones lists the zones a token reads, at most cloudflareMaxZones.
func (m *Module) cfZones(ctx context.Context, token string) ([]CloudflareZone, error) {
	var out []CloudflareZone
	for page := 1; page <= 5 && len(out) < cloudflareMaxZones; page++ {
		var list []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Status string `json:"status"`
			Paused bool   `json:"paused"`
			Plan   struct {
				Name string `json:"name"`
			} `json:"plan"`
		}
		if err := m.cfCall(ctx, token, "GET", "/zones?per_page=50&page="+strconv.Itoa(page), nil, &list); err != nil {
			return nil, err
		}
		for _, z := range list {
			if len(out) < cloudflareMaxZones && validZoneID(z.ID) {
				out = append(out, CloudflareZone{ID: z.ID, Name: clip(z.Name, 253), Status: clip(z.Status, 40), Paused: z.Paused, Plan: clip(z.Plan.Name, 80)})
			}
		}
		if len(list) < 50 {
			break
		}
	}
	return out, nil
}

var zoneID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func validZoneID(id string) bool { return zoneID.MatchString(id) }

// cfEventsQuery reads a zone's security events, oldest first.
const cfEventsQuery = `query ListFirewallEvents($zoneTag: string, $filter: FirewallEventsAdaptiveFilter_InputObject) {
  viewer {
    zones(filter: { zoneTag: $zoneTag }) {
      firewallEventsAdaptive(filter: $filter, limit: ` + "1000" + `, orderBy: [datetime_ASC]) {
        action
        clientAsn
        clientCountryName
        clientIP
        clientRequestHTTPHost
        clientRequestPath
        datetime
        rayName
        ruleId
        source
        userAgent
      }
    }
  }
}`

// cfEvent is one row of firewallEventsAdaptive.
type cfEvent struct {
	Action string `json:"action"`
	// ClientAsn is a number, which the API may send as a string.
	ClientAsn json.Number `json:"clientAsn"`
	Country   string      `json:"clientCountryName"`
	ClientIP  string      `json:"clientIP"`
	Host      string      `json:"clientRequestHTTPHost"`
	Path      string      `json:"clientRequestPath"`
	Datetime  time.Time   `json:"datetime"`
	RayName   string      `json:"rayName"`
	RuleID    string      `json:"ruleId"`
	Source    string      `json:"source"`
	UserAgent string      `json:"userAgent"`
}

// cfAction normalises Cloudflare's action into the event schema's.
func cfAction(action, source string) string {
	a := strings.ToLower(action)
	switch {
	case a == "block" || a == "drop" || strings.Contains(a, "connection_close"):
		if strings.EqualFold(source, "ratelimit") {
			return "rate_limited"
		}
		return "block"
	case strings.Contains(a, "challenge"):
		return "challenge"
	case a == "allow" || a == "bypass" || a == "skip":
		return "allow"
	case a == "log":
		return "log"
	}
	return clip(a, 40)
}

// cfToEvent maps a Cloudflare security event into the event schema.
func cfToEvent(zone string, e cfEvent) (Event, bool) {
	if e.RayName == "" || e.Datetime.IsZero() {
		return Event{}, false
	}
	ev := Event{At: e.Datetime.UTC(), Action: cfAction(e.Action, e.Source), Proto: "http", Host: e.Host, Path: e.Path, UserAgent: e.UserAgent,
		Rule: strings.TrimSpace(e.Source + " " + e.RuleID), Ref: "cf:" + zone + ":" + e.RayName}
	if a, err := netip.ParseAddr(e.ClientIP); err == nil {
		ev.SrcIP = a.Unmap().String()
	}
	if len(e.Country) == 2 && strings.ToUpper(e.Country) == e.Country {
		ev.Geo = e.Country
	}
	if n, err := e.ClientAsn.Int64(); err == nil && n > 0 {
		ev.ASN = n
	}
	return ev, true
}

// cfEvents reads a zone's events after since.
func (m *Module) cfEvents(ctx context.Context, token, zone string, since, until time.Time) ([]cfEvent, error) {
	body := map[string]any{"query": cfEventsQuery, "variables": map[string]any{
		"zoneTag": zone,
		"filter":  map[string]any{"datetime_geq": since.UTC().Format(time.RFC3339), "datetime_leq": until.UTC().Format(time.RFC3339)},
	}}
	var data struct {
		Viewer struct {
			Zones []struct {
				Events []cfEvent `json:"firewallEventsAdaptive"`
			} `json:"zones"`
		} `json:"viewer"`
	}
	if err := m.cfCall(ctx, token, "POST", "/graphql", body, &data); err != nil {
		return nil, err
	}
	if len(data.Viewer.Zones) == 0 {
		return nil, nil
	}
	return data.Viewer.Zones[0].Events, nil
}

// cfConn is a connection with its token opened.
type cfConn struct {
	ID, Name, Token string
}

func (m *Module) openCloudflare(ctx context.Context, id string) (cfConn, error) {
	var c cfConn
	var sealed string
	if err := m.DB.QueryRow(ctx, `SELECT id::text,name,token FROM fw_cloudflare WHERE id::text=$1`, id).Scan(&c.ID, &c.Name, &sealed); err != nil {
		return c, errors.New("There is no such Cloudflare connection")
	}
	if m.Vault == nil {
		return c, errors.New("Secrets cannot be opened")
	}
	var err error
	if c.Token, _, err = m.Vault.OpenFor(cloudflarePurpose, c.ID, sealed); err != nil {
		return c, errors.New("The connection's token could not be opened; save it again")
	}
	return c, nil
}

// readCloudflare reads one connection: its zones, their security level and
// their new security events. When a read of the same connection is already
// running (the first read after adding it, or the background poll), it waits
// for that read to finish instead of returning at once, so a caller such as
// Refresh never sees the connection half-read: zones written but its state
// not yet recorded.
func (m *Module) readCloudflare(ctx context.Context, id string) error {
	done := make(chan struct{})
	if running, busy := m.reading.LoadOrStore("cf:"+id, done); busy {
		if ch, ok := running.(chan struct{}); ok {
			select {
			case <-ch:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	defer func() {
		m.reading.Delete("cf:" + id)
		close(done)
	}()
	s, err := m.Settings(ctx)
	if err != nil {
		return err
	}
	now := m.now().UTC()
	fail := func(msg string) error {
		_, err := m.DB.Exec(ctx, `UPDATE fw_cloudflare SET state='error',message=$2,checked_at=$3 WHERE id::text=$1`, id, clip(msg, 500), now)
		return err
	}
	c, err := m.openCloudflare(ctx, id)
	if err != nil {
		return fail(err.Error())
	}
	zones, err := m.cfZones(ctx, c.Token)
	if err != nil {
		return fail(err.Error())
	}
	cursors := map[string]*time.Time{}
	rows, err := m.DB.Query(ctx, `SELECT zone_id,cursor FROM fw_cloudflare_zones WHERE connection_id::text=$1`, id)
	if err == nil {
		for rows.Next() {
			var z string
			var at *time.Time
			if rows.Scan(&z, &at) == nil {
				cursors[z] = at
			}
		}
		rows.Close()
	}
	problems := 0
	for i := range zones {
		z := &zones[i]
		var level struct {
			Value string `json:"value"`
		}
		if err := m.cfCall(ctx, c.Token, "GET", "/zones/"+url.PathEscape(z.ID)+"/settings/security_level", nil, &level); err == nil {
			z.SecurityLevel = clip(level.Value, 40)
		}
		since := now.Add(-cloudflareBackfill)
		if cur := cursors[z.ID]; cur != nil {
			since = *cur
		}
		if since.Before(now.Add(-cloudflareMaxAge)) {
			since = now.Add(-cloudflareMaxAge)
		}
		next := since
		var written int
		if s.SourceOn("cloudflare") {
			list, err := m.cfEvents(ctx, c.Token, z.ID, since, now)
			if err != nil {
				z.Message = err.Error()
				problems++
			} else {
				events := make([]Event, 0, len(list))
				for _, e := range list {
					if ev, ok := cfToEvent(z.ID, e); ok {
						events = append(events, ev)
						if ev.At.After(next) {
							next = ev.At
						}
					}
				}
				if len(list) < cloudflareBatch {
					// Everything up to now was read.
					next = now
				}
				if len(events) > 0 {
					if written, err = m.Ingest(ctx, "cloudflare", events); err != nil && !errors.Is(err, ErrSourceOff) {
						z.Message = "Could not keep its events"
						problems++
						next = since
					}
				}
			}
		} else {
			next = now
		}
		if _, err := m.DB.Exec(ctx, `INSERT INTO fw_cloudflare_zones(connection_id,zone_id,name,status,paused,plan,security_level,cursor,events,message,checked_at)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
 ON CONFLICT(connection_id,zone_id) DO UPDATE SET name=EXCLUDED.name,status=EXCLUDED.status,paused=EXCLUDED.paused,plan=EXCLUDED.plan,
 security_level=EXCLUDED.security_level,cursor=EXCLUDED.cursor,events=fw_cloudflare_zones.events+EXCLUDED.events,message=EXCLUDED.message,checked_at=EXCLUDED.checked_at`,
			id, z.ID, z.Name, z.Status, z.Paused, z.Plan, z.SecurityLevel, next, written, clip(z.Message, 500), now); err != nil {
			return err
		}
		// Its A and AAAA records, for Firewall Exposure (FW4).
		if records, dnsMsg, err := m.cfRecords(ctx, c.Token, z.ID); err == nil {
			if err := m.keepRecords(ctx, id, z.ID, records, dnsMsg, now); err != nil {
				return err
			}
		} else {
			problems++
		}
		if err := m.auditZone(ctx, id, c.Token, *z); err != nil {
			return err
		}
	}
	ids := make([]string, 0, len(zones))
	for _, z := range zones {
		ids = append(ids, z.ID)
	}
	// Zones the token no longer reads are forgotten.
	if _, err := m.DB.Exec(ctx, `DELETE FROM fw_cloudflare_zones WHERE connection_id::text=$1 AND NOT zone_id=ANY($2)`, id, ids); err != nil {
		return err
	}
	state, msg := "ok", ""
	if problems > 0 {
		state, msg = "warning", fmt.Sprintf("%d of %d zones could not be read fully", problems, len(zones))
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE fw_cloudflare SET state=$2,message=$3,checked_at=$4,ok_at=$4 WHERE id::text=$1`, id, state, msg, now); err != nil {
		return err
	}
	if err = live.Publish(ctx, tx, "/firewall"); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// readCloudflareDue reads connections not read for CloudflareSeconds.
func (m *Module) readCloudflareDue(ctx context.Context) {
	s, err := m.Settings(ctx)
	if err != nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM fw_cloudflare WHERE checked_at IS NULL OR checked_at < $1 ORDER BY checked_at NULLS FIRST LIMIT 20`,
		m.now().Add(-time.Duration(s.CloudflareSeconds)*time.Second))
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err := m.readCloudflare(ctx, id); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Firewall: reading Cloudflare failed", "connection", id, "error", err)
		}
	}
}

func (m *Module) cloudflareConnections(ctx context.Context) ([]CloudflareConnection, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,state,message,checked_at,ok_at,revision,writes,sync FROM fw_cloudflare ORDER BY name`)
	if err != nil {
		return nil, err
	}
	out := []CloudflareConnection{}
	for rows.Next() {
		var c CloudflareConnection
		var sync []byte
		if err := rows.Scan(&c.ID, &c.Name, &c.State, &c.Message, &c.CheckedAt, &c.OKAt, &c.Revision, &c.Writes, &sync); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal(sync, &c.Sync)
		if c.Sync.Zones == nil {
			c.Sync.Zones = []string{}
		}
		c.Zones = []CloudflareZone{}
		out = append(out, c)
	}
	rows.Close()
	for i := range out {
		zr, err := m.DB.Query(ctx, `SELECT zone_id,name,status,paused,plan,security_level,events,message,checked_at,cursor,bots,dns_audit,audited_at FROM fw_cloudflare_zones WHERE connection_id::text=$1 ORDER BY name`, out[i].ID)
		if err != nil {
			return nil, err
		}
		for zr.Next() {
			var z CloudflareZone
			var bots, dns []byte
			if zr.Scan(&z.ID, &z.Name, &z.Status, &z.Paused, &z.Plan, &z.SecurityLevel, &z.Events, &z.Message, &z.CheckedAt, &z.Cursor, &bots, &dns, &z.AuditedAt) == nil {
				_ = json.Unmarshal(bots, &z.Bots)
				_ = json.Unmarshal(dns, &z.DNS)
				out[i].Zones = append(out[i].Zones, z)
			}
		}
		zr.Close()
	}
	return out, nil
}

// CloudflareView is the Cloudflare tab (administrators).
type CloudflareView struct {
	Connections []CloudflareConnection `json:"connections"`
	// Actions counts events by normalised action over 24 hours.
	Actions      map[string]int64 `json:"actions"`
	Hourly       []CloudflareHour `json:"hourly"`
	TopRules     []KeyCount       `json:"topRules"`
	TopCountries []KeyCount       `json:"topCountries"`
	TopHosts     []KeyCount       `json:"topHosts"`
	TopPaths     []KeyCount       `json:"topPaths"`
	TopSources   []KeyCount       `json:"topSources"`
	Recent       []Event          `json:"recent"`
	// Seconds is how often Cloudflare is read.
	Seconds     int       `json:"seconds"`
	GeneratedAt time.Time `json:"generatedAt"`
}

// CloudflareHour is an hour of Cloudflare events.
type CloudflareHour struct {
	At         time.Time `json:"at"`
	Blocked    int64     `json:"blocked"`
	Challenged int64     `json:"challenged"`
	Other      int64     `json:"other"`
}

func (m *Module) cloudflareView(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	s, _ := m.Settings(ctx)
	now := m.now().UTC()
	v := CloudflareView{Actions: map[string]int64{}, Hourly: []CloudflareHour{}, Recent: []Event{}, Seconds: s.CloudflareSeconds, GeneratedAt: now}
	var err error
	if v.Connections, err = m.cloudflareConnections(ctx); err != nil {
		platform.Error(w, 500, "Could not read the Cloudflare connections")
		return
	}
	since := now.Add(-24 * time.Hour)
	if rows, err := m.DB.Query(ctx, `SELECT action,sum(weight) FROM sec_events WHERE source='cloudflare' AND at>=$1 GROUP BY 1`, since); err == nil {
		for rows.Next() {
			var a string
			var n int64
			if rows.Scan(&a, &n) == nil {
				v.Actions[a] = n
			}
		}
		rows.Close()
	}
	end := now.Truncate(time.Hour)
	start := end.Add(-23 * time.Hour)
	by := map[time.Time]CloudflareHour{}
	if rows, err := m.DB.Query(ctx, `SELECT date_trunc('hour',at),COALESCE(sum(weight) FILTER (WHERE action IN ('block','rate_limited')),0),
 COALESCE(sum(weight) FILTER (WHERE action='challenge'),0),COALESCE(sum(weight) FILTER (WHERE action NOT IN ('block','rate_limited','challenge')),0)
 FROM sec_events WHERE source='cloudflare' AND at>=$1 GROUP BY 1`, start); err == nil {
		for rows.Next() {
			var h CloudflareHour
			if rows.Scan(&h.At, &h.Blocked, &h.Challenged, &h.Other) == nil {
				by[h.At.UTC()] = h
			}
		}
		rows.Close()
	}
	for t := start; !t.After(end); t = t.Add(time.Hour) {
		h := by[t]
		h.At = t
		v.Hourly = append(v.Hourly, h)
	}
	top := func(expr string) []KeyCount {
		out := []KeyCount{}
		rows, err := m.DB.Query(ctx, `SELECT `+expr+` k,sum(weight) n FROM sec_events WHERE source='cloudflare' AND at>=$1 AND `+expr+`<>'' GROUP BY 1 ORDER BY 2 DESC,1 LIMIT 10`, since)
		if err != nil {
			return out
		}
		defer rows.Close()
		for rows.Next() {
			var k KeyCount
			if rows.Scan(&k.Key, &k.Count) == nil {
				out = append(out, k)
			}
		}
		return out
	}
	v.TopRules, v.TopCountries, v.TopHosts, v.TopPaths = top("rule"), top("geo"), top("host"), top("path")
	v.TopSources = top("COALESCE(CASE WHEN ip_truncated THEN network(set_masklen(src_ip, CASE WHEN family(src_ip)=4 THEN 24 ELSE 48 END))::text ELSE host(src_ip) END,'')")
	v.Recent, _ = m.queryEvents(ctx, eventFilter{All: true, Envs: []string{}, Source: "cloudflare", Limit: 50})
	platform.JSON(w, 200, v)
}

func (m *Module) listCloudflare(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.cloudflareConnections(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the Cloudflare connections")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) addCloudflare(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CloudflareInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid connection")
		return
	}
	if err := in.check(true); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.Vault == nil {
		platform.Error(w, 500, "Secrets cannot be sealed")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	id := platform.ID()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO fw_cloudflare(id,name,token,created_by) VALUES($1::uuid,$2,$3,$4)`, id, in.Name, m.Vault.SealFor(cloudflarePurpose, id, in.Token), u.Username); err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	// The audit keeps the name, never the token.
	if err = platform.AuditTx(ctx, tx, r, "firewall.cloudflare.add", id, "success", nil, map[string]string{"name": in.Name}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	go func() {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		_ = m.readCloudflare(c, id)
	}()
	platform.JSON(w, 201, CloudflareConnection{ID: id, Name: in.Name, State: "unknown", Revision: 1, Zones: []CloudflareZone{}, Sync: CloudflareSync{Zones: []string{}}})
}

func (m *Module) saveCloudflare(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CloudflareInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid connection")
		return
	}
	if err := in.check(false); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	defer tx.Rollback(ctx)
	var before string
	var rev int
	if err = tx.QueryRow(ctx, `SELECT name,revision FROM fw_cloudflare WHERE id::text=$1 FOR UPDATE`, id).Scan(&before, &rev); err != nil {
		platform.Error(w, 404, "There is no such Cloudflare connection")
		return
	}
	if rev != in.Revision {
		platform.Error(w, 409, "The connection changed since you opened it; reload and try again")
		return
	}
	if in.Token != "" {
		_, err = tx.Exec(ctx, `UPDATE fw_cloudflare SET name=$2,token=$3,revision=revision+1,state='unknown',message='' WHERE id::text=$1`, id, in.Name, m.Vault.SealFor(cloudflarePurpose, id, in.Token))
	} else {
		_, err = tx.Exec(ctx, `UPDATE fw_cloudflare SET name=$2,revision=revision+1 WHERE id::text=$1`, id, in.Name)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "firewall.cloudflare.change", id, "success", map[string]string{"name": before},
		map[string]any{"name": in.Name, "tokenChanged": in.Token != ""}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	platform.JSON(w, 200, map[string]any{"id": id, "revision": rev + 1})
}

func (m *Module) removeCloudflare(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the connection")
		return
	}
	defer tx.Rollback(ctx)
	var active int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM fw_cloudflare_rules WHERE connection_id::text=$1 AND state='active'`, id).Scan(&active); err == nil && active > 0 {
		platform.Error(w, 409, `WeManageIt still has rules or an Under Attack period on this connection's zones; remove them on the Cloudflare tab first`)
		return
	}
	var name string
	if err = tx.QueryRow(ctx, `DELETE FROM fw_cloudflare WHERE id::text=$1 RETURNING name`, id).Scan(&name); err != nil {
		platform.Error(w, 404, "There is no such Cloudflare connection")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "firewall.cloudflare.remove", id, "success", map[string]string{"name": name}, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the connection")
		return
	}
	w.WriteHeader(204)
}

// refreshCloudflare reads a connection now. It changes nothing in
// Cloudflare.
func (m *Module) refreshCloudflare(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	if err := m.readCloudflare(ctx, id); err != nil {
		platform.Error(w, 500, "Could not read Cloudflare")
		return
	}
	list, err := m.cloudflareConnections(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the Cloudflare connections")
		return
	}
	for _, c := range list {
		if c.ID == id {
			platform.JSON(w, 200, c)
			return
		}
	}
	platform.Error(w, 404, "There is no such Cloudflare connection")
}
