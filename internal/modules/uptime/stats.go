package uptime

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"wemanageit/internal/platform"
)

// addUptime fills uptime over 24 hours (minute statistics), 30 days (hour
// statistics) and a year (day statistics), and the average response time
// over 24 hours.
func (m *Module) addUptime(ctx context.Context, list []Monitor, index map[string]int, ids []string) error {
	rows, err := m.DB.Query(ctx, `SELECT monitor_id::text,
 sum(up) FILTER (WHERE period='m' AND bucket>now()-interval '24 hours'),sum(down) FILTER (WHERE period='m' AND bucket>now()-interval '24 hours'),
 sum(up) FILTER (WHERE period='h' AND bucket>now()-interval '30 days'),sum(down) FILTER (WHERE period='h' AND bucket>now()-interval '30 days'),
 sum(up) FILTER (WHERE period='d' AND bucket>now()-interval '365 days'),sum(down) FILTER (WHERE period='d' AND bucket>now()-interval '365 days'),
 sum(latency_sum) FILTER (WHERE period='m' AND bucket>now()-interval '24 hours'),sum(latency_n) FILTER (WHERE period='m' AND bucket>now()-interval '24 hours')
 FROM uptime_stats WHERE monitor_id::text=ANY($1) AND bucket>now()-interval '366 days' GROUP BY monitor_id`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var u24, d24, u30, d30, u1, d1, lsum, ln *int64
		if err := rows.Scan(&id, &u24, &d24, &u30, &d30, &u1, &d1, &lsum, &ln); err != nil {
			return err
		}
		st := &list[index[id]].State
		st.Uptime24h, st.Uptime30d, st.Uptime1y = ratio(u24, d24), ratio(u30, d30), ratio(u1, d1)
		if lsum != nil && ln != nil && *ln > 0 {
			avg := float64(*lsum) / float64(*ln)
			st.AvgLatency24h = &avg
		}
	}
	return rows.Err()
}

func ratio(up, down *int64) *float64 {
	if up == nil || down == nil || *up+*down == 0 {
		return nil
	}
	r := float64(*up) / float64(*up+*down)
	return &r
}

// addRecent adds each monitor's latest n beats, oldest first.
func (m *Module) addRecent(ctx context.Context, list []Monitor, n int) {
	if len(list) == 0 {
		return
	}
	ids := make([]string, len(list))
	index := map[string]int{}
	for i, mon := range list {
		ids[i] = mon.ID
		index[mon.ID] = i
		list[i].State.Recent = []Beat{}
	}
	rows, err := m.DB.Query(ctx, `SELECT x.id::text,b.at,b.status,b.latency_ms,b.message,b.vantage,b.important FROM unnest($1::uuid[]) x(id)
 CROSS JOIN LATERAL (SELECT at,status,latency_ms,message,vantage,important FROM uptime_beats WHERE monitor_id=x.id AND vantage IN ('core','agents') ORDER BY at DESC LIMIT $2) b`, ids, n)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var b Beat
		if rows.Scan(&id, &b.At, &b.Status, &b.LatencyMs, &b.Message, &b.Vantage, &b.Important) == nil {
			r := &list[index[id]].State.Recent
			*r = append(*r, b)
		}
	}
	for i := range list {
		r := list[i].State.Recent
		for a, b := 0, len(r)-1; a < b; a, b = a+1, b-1 {
			r[a], r[b] = r[b], r[a]
		}
	}
}

// Ranges are the history ranges: the statistics period read and the bucket
// width that gives about 300 points.
var ranges = map[string]struct {
	span   time.Duration
	period string
	bucket time.Duration
}{
	"1h":  {time.Hour, "m", time.Minute},
	"6h":  {6 * time.Hour, "m", time.Minute},
	"24h": {24 * time.Hour, "m", 5 * time.Minute},
	"7d":  {7 * 24 * time.Hour, "h", time.Hour},
	"30d": {30 * 24 * time.Hour, "h", 3 * time.Hour},
	"1y":  {365 * 24 * time.Hour, "d", 24 * time.Hour},
}

// Bucket is one point of a monitor's history.
type Bucket struct {
	At          time.Time `json:"at"`
	Up          int       `json:"up"`
	Down        int       `json:"down"`
	Maintenance int       `json:"maintenance"`
	// AvgLatency, MinLatency and MaxLatency are milliseconds; nil when no
	// check in the bucket measured one.
	AvgLatency *float64 `json:"avgLatency"`
	MinLatency *int     `json:"minLatency"`
	MaxLatency *int     `json:"maxLatency"`
}

// History is a monitor's bucketed history over a range.
type History struct {
	Range         string   `json:"range"`
	BucketSeconds int      `json:"bucketSeconds"`
	Uptime        *float64 `json:"uptime"`
	AvgLatency    *float64 `json:"avgLatency"`
	Buckets       []Bucket `json:"buckets"`
}

func (m *Module) stats(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := m.one(r.Context(), id); err != nil {
		platform.Error(w, 404, "Monitor not found")
		return
	}
	name := r.URL.Query().Get("range")
	if name == "" {
		name = "24h"
	}
	rg, ok := ranges[name]
	if !ok {
		platform.Error(w, 400, "The range is 1h, 6h, 24h, 7d, 30d or 1y")
		return
	}
	h, err := m.history(r.Context(), id, name)
	if err != nil {
		platform.Error(w, 500, "Could not load the history")
		return
	}
	h.BucketSeconds = int(rg.bucket / time.Second)
	platform.JSON(w, 200, h)
}

func (m *Module) history(ctx context.Context, id, name string) (History, error) {
	rg := ranges[name]
	h := History{Range: name, Buckets: []Bucket{}}
	rows, err := m.DB.Query(ctx, `SELECT date_bin($4::interval,bucket,'2000-01-01'),sum(up),sum(down),sum(maintenance),sum(latency_sum),sum(latency_n),min(latency_min),max(latency_max)
 FROM uptime_stats WHERE monitor_id=$1 AND period=$2 AND bucket>$3 GROUP BY 1 ORDER BY 1`, id, rg.period, m.now().Add(-rg.span), rg.bucket.String())
	if err != nil {
		return h, err
	}
	defer rows.Close()
	var up, down, lsum, ln int64
	for rows.Next() {
		var b Bucket
		var sum, n int64
		if err := rows.Scan(&b.At, &b.Up, &b.Down, &b.Maintenance, &sum, &n, &b.MinLatency, &b.MaxLatency); err != nil {
			return h, err
		}
		if n > 0 {
			avg := float64(sum) / float64(n)
			b.AvgLatency = &avg
		}
		up, down, lsum, ln = up+int64(b.Up), down+int64(b.Down), lsum+sum, ln+n
		h.Buckets = append(h.Buckets, b)
	}
	h.Uptime = ratio(&up, &down)
	if ln > 0 {
		avg := float64(lsum) / float64(ln)
		h.AvgLatency = &avg
	}
	return h, rows.Err()
}

func (m *Module) beats(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := m.one(r.Context(), id); err != nil {
		platform.Error(w, 404, "Monitor not found")
		return
	}
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if hours <= 0 || hours > 24 {
		hours = 1
	}
	rows, err := m.DB.Query(r.Context(), `SELECT at,status,latency_ms,message,vantage,important FROM uptime_beats WHERE monitor_id=$1 AND at>$2 AND vantage IN ('core','agents') ORDER BY at DESC LIMIT 5000`,
		id, m.now().Add(-time.Duration(hours)*time.Hour))
	if err != nil {
		platform.Error(w, 500, "Could not load beats")
		return
	}
	defer rows.Close()
	out := []Beat{}
	for rows.Next() {
		var b Beat
		if err := rows.Scan(&b.At, &b.Status, &b.LatencyMs, &b.Message, &b.Vantage, &b.Important); err != nil {
			platform.Error(w, 500, "Could not load beats")
			return
		}
		out = append(out, b)
	}
	platform.JSON(w, 200, out)
}

// events lists important beats, newest first; before pages back.
func (m *Module) events(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := m.one(r.Context(), id); err != nil {
		platform.Error(w, 404, "Monitor not found")
		return
	}
	before := m.now().Add(time.Minute)
	if b := r.URL.Query().Get("before"); b != "" {
		t, err := time.Parse(time.RFC3339Nano, b)
		if err != nil {
			platform.Error(w, 400, "before is an RFC 3339 time")
			return
		}
		before = t
	}
	rows, err := m.DB.Query(r.Context(), `SELECT at,status,latency_ms,message,vantage,important FROM uptime_beats WHERE monitor_id=$1 AND important AND at<$2 AND vantage IN ('core','agents') ORDER BY at DESC LIMIT 100`, id, before)
	if err != nil {
		platform.Error(w, 500, "Could not load events")
		return
	}
	defer rows.Close()
	out := []Beat{}
	for rows.Next() {
		var b Beat
		if err := rows.Scan(&b.At, &b.Status, &b.LatencyMs, &b.Message, &b.Vantage, &b.Important); err != nil {
			platform.Error(w, 500, "Could not load events")
			return
		}
		out = append(out, b)
	}
	platform.JSON(w, 200, out)
}

// clearBeats deletes a monitor's beats, or with ?what=stats its statistics
// too (Kuma's "clear data").
func (m *Module) clearBeats(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if _, err := m.one(r.Context(), id); err != nil {
		platform.Error(w, 404, "Monitor not found")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not clear the history")
		return
	}
	defer tx.Rollback(r.Context())
	what := r.URL.Query().Get("what")
	q := `DELETE FROM uptime_beats WHERE monitor_id=$1`
	if what == "events" {
		q += ` AND important`
	}
	if _, err := tx.Exec(r.Context(), q, id); err != nil {
		platform.Error(w, 500, "Could not clear the history")
		return
	}
	if what != "events" {
		if _, err := tx.Exec(r.Context(), `DELETE FROM uptime_journey_runs WHERE monitor_id=$1`, id); err != nil {
			platform.Error(w, 500, "Could not clear the history")
			return
		}
	}
	if what == "stats" {
		if _, err := tx.Exec(r.Context(), `DELETE FROM uptime_stats WHERE monitor_id=$1`, id); err != nil {
			platform.Error(w, 500, "Could not clear the history")
			return
		}
	}
	if err := platform.AuditTx(r.Context(), tx, r, "uptime.monitor.clear", "uptime-monitor:"+id, "success", nil, map[string]string{"what": what}); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not clear the history")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// response is the last saved response body, for people who may change the
// monitor.
func (m *Module) response(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var sealed string
	if err := m.DB.QueryRow(r.Context(), `SELECT response FROM uptime_state WHERE monitor_id::text=$1`, r.PathValue("id")).Scan(&sealed); err != nil {
		platform.Error(w, 404, "Monitor not found")
		return
	}
	body := ""
	if sealed != "" {
		var err error
		if body, err = m.Vault.Open(sealed); err != nil {
			platform.Error(w, 500, "Could not read the response")
			return
		}
	}
	platform.JSON(w, 200, map[string]string{"body": body})
}

func (m *Module) screenshot(w http.ResponseWriter, r *http.Request) {
	var shot []byte
	if err := m.DB.QueryRow(r.Context(), `SELECT screenshot FROM uptime_state WHERE monitor_id::text=$1`, r.PathValue("id")).Scan(&shot); err != nil || len(shot) == 0 {
		platform.Error(w, 404, "No screenshot")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write(shot)
}

// Overview summarises every monitor for the Status overview.
type Overview struct {
	Counts map[string]int `json:"counts"`
	// Attention lists monitors that are down or pending, and certificates
	// expiring within the warning days.
	Attention []Attention `json:"attention"`
	// Uptime24h is across every active monitor.
	Uptime24h *float64 `json:"uptime24h"`
	// Checks is how many checks ran since Core started; Overran how many
	// were skipped because the previous one was still running.
	Checks    int64 `json:"checks"`
	Overran   int64 `json:"overran"`
	Scheduler bool  `json:"scheduler"`
	// Maintenance lists active and upcoming windows.
	Maintenance []WindowStatus `json:"maintenance"`
}

// Attention is a monitor that needs a look.
type Attention struct {
	MonitorID string     `json:"monitorId"`
	Name      string     `json:"name"`
	Status    string     `json:"status"`
	Message   string     `json:"message"`
	Since     *time.Time `json:"since"`
	// Kind is status or certificate.
	Kind string `json:"kind"`
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	o := Overview{Counts: map[string]int{}, Attention: []Attention{}, Checks: m.sched.checks.Load(), Overran: m.sched.overran.Load(), Scheduler: m.sched.running.Load()}
	rows, err := m.DB.Query(ctx, `SELECT m.id::text,m.name,m.active,COALESCE(s.status,'unknown'),COALESCE(s.message,''),s.last_change,
 (s.cert->>'notAfter')::timestamptz,m.cert_expiry FROM uptime_monitors m LEFT JOIN uptime_state s ON s.monitor_id=m.id`)
	if err != nil {
		platform.Error(w, 500, "Could not load monitors")
		return
	}
	var days []int32
	_ = m.DB.QueryRow(ctx, `SELECT cert_days FROM uptime_settings WHERE id=1`).Scan(&days)
	warn := 21
	for _, d := range days {
		warn = max(warn, int(d))
	}
	// In resource mode the overview covers the monitors the person may read.
	reach := platform.Reaching(r, "read")
	var scope []string
	if !platform.Everything(reach) {
		scope = []string{}
	}
	for rows.Next() {
		var a Attention
		var active, certExpiry bool
		var notAfter *time.Time
		if err := rows.Scan(&a.MonitorID, &a.Name, &active, &a.Status, &a.Message, &a.Since, &notAfter, &certExpiry); err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not load monitors")
			return
		}
		if scope != nil {
			if !reach("uptime-monitor", a.MonitorID) {
				continue
			}
			scope = append(scope, a.MonitorID)
		}
		if !active {
			a.Status = "paused"
		}
		o.Counts[a.Status]++
		o.Counts["total"]++
		if a.Status == "down" || a.Status == "pending" {
			a.Kind = "status"
			o.Attention = append(o.Attention, a)
		}
		if active && certExpiry && notAfter != nil && notAfter.Before(m.now().Add(time.Duration(warn)*24*time.Hour)) {
			left := int(time.Until(*notAfter).Hours() / 24)
			o.Attention = append(o.Attention, Attention{MonitorID: a.MonitorID, Name: a.Name, Status: a.Status, Kind: "certificate",
				Message: "Certificate expires in " + strconv.Itoa(left) + " days", Since: notAfter})
		}
	}
	rows.Close()
	var up, down *int64
	_ = m.DB.QueryRow(ctx, `SELECT sum(up),sum(down) FROM uptime_stats s JOIN uptime_monitors m ON m.id=s.monitor_id AND m.active WHERE period='m' AND bucket>now()-interval '24 hours'
 AND ($1::text[] IS NULL OR m.id::text=ANY($1))`, scope).Scan(&up, &down)
	o.Uptime24h = ratio(up, down)
	o.Maintenance, _ = m.windowStatus(ctx, 7*24*time.Hour)
	o.Maintenance = scopedWindows(o.Maintenance, reach)
	platform.JSON(w, 200, o)
}

// prune deletes beats past the retention and statistics past theirs, in
// batches so no transaction grows large.
func (m *Module) prune(ctx context.Context, now time.Time) error {
	var days, passed, failed int
	if err := m.DB.QueryRow(ctx, `SELECT retention_days,journey_passed_days,journey_failed_days FROM uptime_settings WHERE id=1`).Scan(&days, &passed, &failed); err != nil {
		return err
	}
	steps := []struct {
		q      string
		before time.Time
	}{
		{`DELETE FROM uptime_beats WHERE ctid IN (SELECT ctid FROM uptime_beats WHERE at<$1 LIMIT 10000)`, now.AddDate(0, 0, -days)},
		{`DELETE FROM uptime_journey_runs WHERE ctid IN (SELECT ctid FROM uptime_journey_runs WHERE up AND at<$1 LIMIT 10000)`, now.AddDate(0, 0, -passed)},
		{`DELETE FROM uptime_journey_runs WHERE ctid IN (SELECT ctid FROM uptime_journey_runs WHERE NOT up AND at<$1 LIMIT 10000)`, now.AddDate(0, 0, -failed)},
		{`UPDATE uptime_journey_runs SET screenshot='' WHERE ctid IN (SELECT ctid FROM uptime_journey_runs WHERE screenshot<>'' AND screenshot_until<$1 LIMIT 10000)`, now},
		{`DELETE FROM uptime_stats WHERE ctid IN (SELECT ctid FROM uptime_stats WHERE period='m' AND bucket<$1 LIMIT 10000)`, now.Add(-26 * time.Hour)},
		{`DELETE FROM uptime_stats WHERE ctid IN (SELECT ctid FROM uptime_stats WHERE period='h' AND bucket<$1 LIMIT 10000)`, now.AddDate(0, 0, -92)},
		{`DELETE FROM uptime_stats WHERE ctid IN (SELECT ctid FROM uptime_stats WHERE period='d' AND bucket<$1 LIMIT 10000)`, now.AddDate(-5, 0, 0)},
	}
	for _, s := range steps {
		for {
			tag, err := m.DB.Exec(ctx, s.q, s.before)
			if err != nil {
				return err
			}
			if tag.RowsAffected() < 10000 {
				break
			}
		}
	}
	return nil
}
