package firewall

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Event is a security event in the normalised schema (sec_events). Source
// is one of Sources; Action is what happened (block, allow, log, ban,
// unban, expire, ruleset_changed); Rule names the rule, jail, scenario or
// log prefix. Ref, when set, makes the event unique per source, so a
// source that hands the same event over twice stores it once.
type Event struct {
	ID            int64     `json:"id"`
	At            time.Time `json:"at"`
	Source        string    `json:"source"`
	Action        string    `json:"action"`
	SrcIP         string    `json:"srcIp"`
	DstIP         string    `json:"dstIp"`
	Truncated     bool      `json:"truncated"`
	Port          int       `json:"port,omitempty"`
	Proto         string    `json:"proto"`
	Rule          string    `json:"rule"`
	EnvironmentID string    `json:"environmentId,omitempty"`
	Server        string    `json:"server,omitempty"`
	Geo           string    `json:"geo"`
	ASN           int64     `json:"asn,omitempty"`
	ASOrg         string    `json:"asOrg"`
	Confidence    *int      `json:"confidence,omitempty"`
	// Weight is how many events this one stands for when its source was
	// sampled (1 when it was not).
	Weight int    `json:"weight"`
	Ref    string `json:"-"`
	// HTTP requests (proxies and Cloudflare): the host asked for, the
	// method, the path without its query string, the response status and
	// the user agent.
	Host      string `json:"host,omitempty"`
	Method    string `json:"method,omitempty"`
	Path      string `json:"path,omitempty"`
	Status    int    `json:"status,omitempty"`
	UserAgent string `json:"userAgent,omitempty"`
}

// EventSource hands over another integration's events, from a cursor it
// keeps itself: Since returns events after cursor (at most limit) and the
// new cursor. The Fail2ban module's history is one (Fail2banEvents); the
// CrowdSec integration registers its own with AddEventSource, or writes
// with Ingest.
type EventSource interface {
	Name() string
	Since(ctx context.Context, cursor int64, limit int) ([]Event, int64, error)
}

// AddEventSource registers an event source; the background loop pulls it.
func (m *Module) AddEventSource(s EventSource) {
	m.mu.Lock()
	m.events = append(m.events, s)
	m.mu.Unlock()
}

// bucket is a source's write budget for the current minute.
type bucket struct {
	minute time.Time
	used   int
}

// admit says how many of n new events of a source fit its budget this
// minute (the rest are sampled).
func (m *Module) admit(source string, n, perMinute int) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now().Truncate(time.Minute)
	b := m.budget[source]
	if b == nil || !b.minute.Equal(now) {
		b = &bucket{minute: now}
		m.budget[source] = b
	}
	room := perMinute - b.used
	if room < 0 {
		room = 0
	}
	// Under pressure a source keeps at least a few events a minute, so a
	// flood stays visible.
	if room == 0 && n > 0 {
		room = 1
	}
	if n < room {
		room = n
	}
	b.used += room
	return room
}

// ErrSourceOff is returned for a source turned off in the settings.
var ErrSourceOff = errors.New("This event source is turned off in the firewall settings")

// Ingest writes events of one source: the one writer every source goes
// through. A source over its budget (EventsPerMinute) is sampled: the
// events kept are spread over the batch and each carries the weight of
// those left out. Addresses older than the settings' FullIPDays are
// truncated before they are stored.
func (m *Module) Ingest(ctx context.Context, source string, events []Event) (int, error) {
	if !known(source) {
		return 0, errors.New("Unknown event source " + source)
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return 0, err
	}
	if !s.SourceOn(source) {
		return 0, ErrSourceOff
	}
	if len(events) == 0 {
		return 0, nil
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	n, err := m.write(ctx, tx, s, source, events)
	if err != nil {
		return 0, err
	}
	return n, tx.Commit(ctx)
}

// write is Ingest inside tx.
func (m *Module) write(ctx context.Context, tx pgx.Tx, s Settings, source string, events []Event) (int, error) {
	keep := m.admit(source, len(events), s.EventsPerMinute)
	if keep == 0 {
		return 0, nil
	}
	weight := 1
	chosen := events
	if keep < len(events) {
		chosen = make([]Event, 0, keep)
		step := float64(len(events)) / float64(keep)
		for i := 0; i < keep; i++ {
			chosen = append(chosen, events[int(float64(i)*step)])
		}
		weight = (len(events) + keep - 1) / keep
	}
	cutoff := m.now().Add(-time.Duration(s.FullIPDays) * 24 * time.Hour)
	geo := m.geoLookup()
	// One round trip per batch, not per event: at realistic rates (see
	// TestIngestBudget) a row-by-row insert was most of the cost.
	batch := &pgx.Batch{}
	for _, e := range chosen {
		if e.At.IsZero() {
			e.At = m.now()
		}
		w := e.Weight
		if w < 1 {
			w = 1
		}
		w *= weight
		src, dst := addrOrNil(e.SrcIP), addrOrNil(e.DstIP)
		truncated := false
		if e.At.Before(cutoff) {
			src, dst, truncated = truncate(src), truncate(dst), true
		}
		if src != nil && e.Geo == "" && geo != nil {
			if a, err := netip.ParseAddr(e.SrcIP); err == nil {
				e.Geo, e.ASN, e.ASOrg = geo.lookup(a)
			}
		}
		var env any
		if e.EnvironmentID != "" {
			env = e.EnvironmentID
		}
		var asn any
		if e.ASN > 0 {
			asn = e.ASN
		}
		batch.Queue(`INSERT INTO sec_events(at,source,action,src_ip,dst_ip,ip_truncated,port,proto,rule,environment_id,geo,asn,as_org,confidence,weight,ref,host,method,path,status,user_agent)
 VALUES($1,$2,$3,$4::inet,$5::inet,$6,NULLIF($7,0),$8,$9,$10::uuid,$11,$12,$13,$14,$15,$16,$17,$18,$19,NULLIF($20,0),$21) ON CONFLICT (source,ref) WHERE ref<>'' DO NOTHING`,
			e.At.UTC(), source, clip(e.Action, 40), src, dst, truncated, e.Port, clip(e.Proto, 16), clip(e.Rule, 200), env, clip(e.Geo, 2), asn, clip(e.ASOrg, 200), e.Confidence, w, clip(e.Ref, 200),
			clip(e.Host, 200), clip(e.Method, 16), clip(stripQuery(e.Path), 200), e.Status, clip(e.UserAgent, 200))
	}
	br := tx.SendBatch(ctx, batch)
	written := 0
	for range batch.Len() {
		tag, err := br.Exec()
		if err != nil {
			br.Close()
			return written, err
		}
		written += int(tag.RowsAffected())
	}
	return written, br.Close()
}

// stripQuery drops a path's query string and fragment, which can carry
// tokens or personal data.
func stripQuery(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		return p[:i]
	}
	return p
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// addrOrNil is an address for an inet column, nil when there is none.
func addrOrNil(s string) *string {
	if a, err := netip.ParseAddr(s); err == nil {
		v := a.Unmap().String()
		return &v
	}
	if p, err := netip.ParsePrefix(s); err == nil {
		v := p.String()
		return &v
	}
	return nil
}

// truncate keeps an address's network: /24 of IPv4, /48 of IPv6.
func truncate(a *string) *string {
	if a == nil {
		return nil
	}
	p, err := TruncatedPrefix(*a)
	if err != nil {
		return nil
	}
	v := p.String()
	return &v
}

// TruncatedPrefix is the network an address is stored as once it is no
// longer kept whole.
func TruncatedPrefix(s string) (netip.Prefix, error) {
	var a netip.Addr
	if p, err := netip.ParsePrefix(s); err == nil {
		a = p.Addr()
	} else if a, err = netip.ParseAddr(s); err != nil {
		return netip.Prefix{}, err
	}
	a = a.Unmap()
	bits := 24
	if a.Is6() {
		bits = 48
	}
	return a.Prefix(bits)
}

// truncateOld truncates addresses of events older than FullIPDays.
func (m *Module) truncateOld(ctx context.Context, s Settings) (int64, error) {
	tag, err := m.DB.Exec(ctx, `UPDATE sec_events SET
 src_ip=CASE WHEN src_ip IS NULL THEN NULL ELSE network(set_masklen(src_ip, CASE WHEN family(src_ip)=4 THEN 24 ELSE 48 END))::inet END,
 dst_ip=CASE WHEN dst_ip IS NULL THEN NULL ELSE network(set_masklen(dst_ip, CASE WHEN family(dst_ip)=4 THEN 24 ELSE 48 END))::inet END,
 ip_truncated=true WHERE NOT ip_truncated AND at < $1`, m.now().Add(-time.Duration(s.FullIPDays)*24*time.Hour))
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// prune removes events older than EventDays.
func (m *Module) prune(ctx context.Context, s Settings) error {
	_, err := m.DB.Exec(ctx, `DELETE FROM sec_events WHERE at < $1`, m.now().Add(-time.Duration(s.EventDays)*24*time.Hour))
	return err
}

// pullSources pulls registered event sources from their cursors, kept in
// the settings table under firewall.cursors.
func (m *Module) pullSources(ctx context.Context) {
	m.mu.Lock()
	sources := append([]EventSource(nil), m.events...)
	m.mu.Unlock()
	if len(sources) == 0 {
		return
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return
	}
	cursors := map[string]int64{}
	_ = m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key='firewall.cursors'`).Scan(&cursors)
	changed := false
	for _, src := range sources {
		if !s.SourceOn(src.Name()) {
			continue
		}
		events, next, err := src.Since(ctx, cursors[src.Name()], 5000)
		if err != nil {
			if ctx.Err() == nil {
				slog.WarnContext(ctx, "Firewall: reading an event source failed", "source", src.Name(), "error", err)
			}
			continue
		}
		if len(events) > 0 {
			if _, err := m.Ingest(ctx, src.Name(), events); err != nil && !errors.Is(err, ErrSourceOff) {
				slog.WarnContext(ctx, "Firewall: writing events failed", "source", src.Name(), "error", err)
				continue
			}
		}
		if next != cursors[src.Name()] {
			cursors[src.Name()], changed = next, true
		}
	}
	if changed {
		_, _ = m.DB.Exec(ctx, `INSERT INTO settings(key,value) VALUES('firewall.cursors',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, cursors)
	}
}
