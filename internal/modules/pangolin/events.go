package pangolin

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

const eventsSchema = `ALTER TABLE pangolin_connections ADD COLUMN IF NOT EXISTS stream_token_hash text NOT NULL DEFAULT '';
ALTER TABLE pangolin_connections ADD COLUMN IF NOT EXISTS events_cursor timestamptz;
ALTER TABLE pangolin_connections ADD COLUMN IF NOT EXISTS events_pending_end timestamptz;
ALTER TABLE pangolin_connections ADD COLUMN IF NOT EXISTS events_newest timestamptz;
ALTER TABLE pangolin_connections ADD COLUMN IF NOT EXISTS events_polled_at timestamptz;
ALTER TABLE pangolin_connections ADD COLUMN IF NOT EXISTS streamed_at timestamptz;
ALTER TABLE pangolin_connections ADD COLUMN IF NOT EXISTS events_note text NOT NULL DEFAULT '';
ALTER TABLE pangolin_connections ADD COLUMN IF NOT EXISTS events_retention_days integer NOT NULL DEFAULT 90;
ALTER TABLE pangolin_connections ADD COLUMN IF NOT EXISTS health_state jsonb NOT NULL DEFAULT '{}';
CREATE TABLE IF NOT EXISTS pangolin_events(connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,key text NOT NULL,kind text NOT NULL,at timestamptz NOT NULL,
 actor text NOT NULL DEFAULT '',action text NOT NULL DEFAULT '',detail jsonb NOT NULL DEFAULT '{}',source text NOT NULL,received_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(connection_id,key));
CREATE INDEX IF NOT EXISTS pangolin_events_at ON pangolin_events(connection_id,at DESC);`

// Event is an access, request, connection or administrative event from
// Pangolin (streamed or polled), or a health change WeManageIt saw.
type Event struct {
	Kind   string          `json:"kind"`
	At     time.Time       `json:"at"`
	Actor  string          `json:"actor"`
	Action string          `json:"action"`
	Detail json.RawMessage `json:"detail"`
	Source string          `json:"source"`
}

// EventStatus is how events arrive and how fresh they are: streaming is
// configured with an ingestion token; polling reads the action log when the
// edition allows it.
type EventStatus struct {
	Streaming     bool       `json:"streaming"`
	StreamedAt    *time.Time `json:"streamedAt"`
	Polling       string     `json:"polling"`
	PolledAt      *time.Time `json:"polledAt"`
	Cursor        *time.Time `json:"cursor"`
	Stale         bool       `json:"stale"`
	Note          string     `json:"note"`
	RetentionDays int        `json:"retentionDays"`
	Events        []Event    `json:"events"`
}

// Health alerts' keys and the alert type, raised through Alerters.
const HealthAlert = "pangolin_health"

var secretField = regexp.MustCompile(`(?i)password|secret|token|apikey|api_key|authorization|cookie|pincode`)

// redact drops credential-like fields from event data before keeping it.
func redact(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, val := range x {
			if secretField.MatchString(k) {
				out[k] = "[redacted]"
				continue
			}
			out[k] = redact(val)
		}
		return out
	case []any:
		for i := range x {
			x[i] = redact(x[i])
		}
		return x
	}
	return v
}

func eventKey(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

// keep stores an event once; it reports whether it was new. Administrative
// actions are also written to WeManageIt's audit log, attributed to
// Pangolin.
func (m *Module) keep(ctx context.Context, conn Connection, key, kind string, at time.Time, actor, action string, data any, source string) (bool, error) {
	detail, _ := json.Marshal(redact(data))
	tag, err := m.DB.Exec(ctx, `INSERT INTO pangolin_events(connection_id,key,kind,at,actor,action,detail,source) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`,
		conn.ID, key, kind, at, actor, action, detail, source)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	if kind == "action" && action != "" {
		_, _ = m.DB.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,$2,$3,'external')`, "pangolin:"+actor, "pangolin."+action, conn.Name+"/"+conn.OrgID)
	}
	return true, nil
}

// enableStream creates the destination WeManageIt receives events at, in
// Pangolin (where the edition allows event streaming), with a new token.
func (m *Module) enableStream(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		URL string `json:"url"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	// By default, the public origin people and Pangolin reach WeManageIt at.
	if in.URL == "" {
		_ = m.DB.QueryRow(r.Context(), `SELECT public_url FROM auth_settings`).Scan(&in.URL)
	}
	u, err := url.Parse(in.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		platform.Error(w, 400, "Pangolin streams events over https: set the public origin under Settings → Authentication, or give the https address Pangolin reaches WeManageIt at")
		return
	}
	c, conn, err := m.Connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	token := hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	config, _ := json.Marshal(map[string]any{"name": "WeManageIt", "url": strings.TrimRight(in.URL, "/") + "/hooks/pangolin/" + conn.ID + "/events", "authType": "bearer", "bearerToken": token,
		"headers": []any{}, "format": "json_array", "useBodyTemplate": false})
	body := map[string]any{"type": "http", "config": string(config), "enabled": true, "sendActionLogs": true, "sendAccessLogs": true, "sendConnectionLogs": true, "sendRequestLogs": false}
	if err = c.Do(r.Context(), "PUT", "/org/"+url.PathEscape(conn.OrgID)+"/event-streaming-destination", body, nil); err != nil {
		platform.Error(w, 502, Explain("Streaming events", err).Error())
		return
	}
	if _, err = m.DB.Exec(r.Context(), `UPDATE pangolin_connections SET stream_token_hash=$2 WHERE id::text=$1`, conn.ID, hex.EncodeToString(sum[:])); err != nil {
		platform.Error(w, 500, "Could not save the stream")
		return
	}
	platform.Audit(m.DB, r, "pangolin.events.stream", conn.ID, "success")
	platform.JSON(w, 200, map[string]any{"ok": true})
}

// ingest receives streamed events. It is authenticated by the stream's
// bearer token, not a session, and accepts Pangolin's json_array, ndjson
// and single-event bodies.
func (m *Module) ingest(w http.ResponseWriter, r *http.Request) {
	conn, err := m.Get(r.Context(), r.PathValue("id"))
	var want string
	if err == nil {
		_ = m.DB.QueryRow(r.Context(), `SELECT stream_token_hash FROM pangolin_connections WHERE id::text=$1`, conn.ID).Scan(&want)
	}
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	sum := sha256.Sum256([]byte(token))
	if err != nil || want == "" || subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(want)) != 1 {
		platform.Error(w, 401, "Unknown event stream")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		platform.Error(w, 400, "Could not read the events")
		return
	}
	type streamed struct {
		Event     string         `json:"event"`
		Timestamp time.Time      `json:"timestamp"`
		Data      map[string]any `json:"data"`
	}
	events := []streamed{}
	trimmed := bytes.TrimSpace(raw)
	switch {
	case bytes.HasPrefix(trimmed, []byte("[")):
		err = json.Unmarshal(trimmed, &events)
	case bytes.Count(trimmed, []byte("\n")) > 0:
		sc := bufio.NewScanner(bytes.NewReader(trimmed))
		sc.Buffer(make([]byte, 1<<20), 8<<20)
		for sc.Scan() && err == nil {
			var e streamed
			if line := bytes.TrimSpace(sc.Bytes()); len(line) > 0 {
				err = json.Unmarshal(line, &e)
				events = append(events, e)
			}
		}
	default:
		var e streamed
		err = json.Unmarshal(trimmed, &e)
		events = append(events, e)
	}
	if err != nil {
		platform.Error(w, 400, "Events are a JSON array, NDJSON or one JSON object")
		return
	}
	added, duplicates := 0, 0
	for _, e := range events {
		if e.Event == "" || e.Timestamp.IsZero() {
			continue
		}
		id := fmt.Sprint(e.Data["id"])
		key := "stream:" + e.Event + ":" + id
		if e.Data["id"] == nil {
			b, _ := json.Marshal(e.Data)
			key = "stream:" + eventKey(e.Event, e.Timestamp.String(), string(b))
		}
		actor, _ := e.Data["actor"].(string)
		action, _ := e.Data["action"].(string)
		isNew, err := m.keep(r.Context(), conn, key, e.Event, e.Timestamp, actor, action, e.Data, "stream")
		if err != nil {
			platform.Error(w, 500, "Could not keep the events")
			return
		}
		if isNew {
			added++
		} else {
			duplicates++
		}
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE pangolin_connections SET streamed_at=now() WHERE id::text=$1`, conn.ID)
	platform.JSON(w, 200, map[string]int{"added": added, "duplicates": duplicates})
}

// pollEvents reads the action log since the cursor. Pangolin returns it
// newest first, so when one poll cannot read everything, the unread events
// are the oldest: they stay a pending window (cursor to pendingEnd) that
// later polls keep reading back through, and the cursor only moves past
// events that were all read. Without a license for the log, it records that
// the edition has none.
func (m *Module) pollEvents(ctx context.Context, c *Client, conn Connection) error {
	p, err := m.Profile(ctx, c, conn)
	if err != nil {
		return err
	}
	note := func(s string) {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE pangolin_connections SET events_note=$2 WHERE id::text=$1`, conn.ID, s)
	}
	if err := p.Require("actionLogs", "Reading Pangolin's action log"); err != nil {
		note(err.Error() + ". Site and target health are still followed.")
		return nil
	}
	var cursor, pendingEnd, newest *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT events_cursor,events_pending_end,events_newest FROM pangolin_connections WHERE id::text=$1`, conn.ID).Scan(&cursor, &pendingEnd, &newest)
	start := time.Now().Add(-24 * time.Hour).UTC().Truncate(time.Second)
	if cursor != nil {
		start = *cursor
	}
	end := time.Now().UTC().Add(time.Second).Truncate(time.Second)
	if pendingEnd != nil {
		end = *pendingEnd
	}
	page, pages := m.EventPage, m.EventPages
	if page <= 0 {
		page = 1000
	}
	if pages <= 0 {
		pages = 20
	}
	read, total := 0, 0
	var oldest *time.Time
	for i := 0; i < pages; i++ {
		var data struct {
			Log []struct {
				Action    string          `json:"action"`
				ActorType string          `json:"actorType"`
				ActorID   string          `json:"actorId"`
				Actor     string          `json:"actor"`
				Timestamp int64           `json:"timestamp"`
				Metadata  json.RawMessage `json:"metadata"`
			} `json:"log"`
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		q := url.Values{"timeStart": {start.Format(time.RFC3339)}, "timeEnd": {end.Format(time.RFC3339)}, "limit": {strconv.Itoa(page)}, "offset": {strconv.Itoa(i * page)}}
		if err := c.Get(ctx, "/org/"+url.PathEscape(conn.OrgID)+"/logs/action?"+q.Encode(), &data); err != nil {
			note("Polling the action log failed: " + err.Error())
			return err
		}
		total = data.Pagination.Total
		for _, l := range data.Log {
			at := time.Unix(l.Timestamp, 0).UTC()
			if newest == nil || at.After(*newest) {
				t := at
				newest = &t
			}
			if oldest == nil || at.Before(*oldest) {
				t := at
				oldest = &t
			}
			var meta any
			_ = json.Unmarshal(l.Metadata, &meta)
			key := "poll:" + eventKey(l.Action, l.ActorID, strconv.FormatInt(l.Timestamp, 10), string(l.Metadata))
			if _, err := m.keep(ctx, conn, key, "action", at, l.Actor, l.Action, map[string]any{"actorType": l.ActorType, "actorId": l.ActorID, "metadata": meta}, "poll"); err != nil {
				return err
			}
		}
		read += len(data.Log)
		if len(data.Log) < page {
			break
		}
	}
	text := ""
	if total > read && oldest != nil {
		// The oldest are unread: keep them pending, overlapping the oldest
		// second read (duplicates are recognized), and continue next poll.
		next := oldest.Add(time.Second)
		if pendingEnd != nil && !next.Before(*pendingEnd) {
			// More events in one second than a poll reads: skip past them.
			next = *oldest
			text = fmt.Sprintf("Gap: more events at %s than one poll reads; some were not imported.", oldest.Format(time.RFC3339))
		} else {
			text = fmt.Sprintf("Catching up: %d of %d older events read; the next poll continues before %s.", read, total, next.Format(time.RFC3339))
		}
		_, err = m.DB.Exec(ctx, `UPDATE pangolin_connections SET events_pending_end=$2,events_newest=$3,events_polled_at=now(),events_note=$4 WHERE id::text=$1`, conn.ID, next, newest, text)
		return err
	}
	// Everything up to end is read: the cursor moves to the newest event
	// seen across the whole catch-up.
	moved := start
	if newest != nil && newest.After(moved) {
		moved = *newest
	}
	_, err = m.DB.Exec(ctx, `UPDATE pangolin_connections SET events_cursor=$2,events_pending_end=NULL,events_newest=NULL,events_polled_at=now(),events_note='' WHERE id::text=$1`, conn.ID, moved)
	return err
}

// health compares sites and targets with the last import, keeps changes
// as events and raises or resolves alerts through Alerters. Unknown health
// is not reported as a problem or as recovery.
func (m *Module) health(ctx context.Context, conn Connection) error {
	inv, err := m.Inventory(ctx, conn.ID)
	if err != nil {
		return err
	}
	var raw []byte
	_ = m.DB.QueryRow(ctx, `SELECT health_state FROM pangolin_connections WHERE id::text=$1`, conn.ID).Scan(&raw)
	before := map[string]string{}
	_ = json.Unmarshal(raw, &before)
	now := map[string]string{}
	names := map[string]string{}
	envs := map[string]string{}
	for _, s := range inv.Sites {
		k := "site:" + strconv.Itoa(s.SiteID)
		now[k] = map[bool]string{true: "online", false: "offline"}[s.Online]
		names[k], envs[k] = "Site "+s.Name, s.EnvironmentID
	}
	unknown := map[string]bool{}
	for _, r := range inv.Resources {
		for _, mp := range r.Mappings {
			if mp.Target != nil && mp.Target.Enabled && (mp.Target.HealthStatus == nil || *mp.Target.HealthStatus == "" || *mp.Target.HealthStatus == "unknown") {
				unknown["target:"+strconv.Itoa(mp.Target.TargetID)] = true
			}
			if mp.Target == nil || !mp.Target.Enabled || mp.Target.HealthStatus == nil || *mp.Target.HealthStatus == "" || *mp.Target.HealthStatus == "unknown" {
				continue
			}
			k := "target:" + strconv.Itoa(mp.Target.TargetID)
			now[k] = *mp.Target.HealthStatus
			names[k] = fmt.Sprintf("%s target %s:%d", r.Name, mp.Target.IP, mp.Target.Port)
			envs[k] = mp.EnvironmentID
		}
	}
	for k, v := range before {
		if _, seen := now[k]; !seen && unknown[k] {
			now[k] = v
		}
	}
	keys := make([]string, 0, len(now))
	for k := range now {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	at := time.Now().UTC()
	for _, k := range keys {
		state, prev := now[k], before[k]
		if state == prev {
			continue
		}
		bad := state == "offline" || state == "unhealthy"
		if prev == "" && !bad {
			continue
		}
		_, _ = m.keep(ctx, conn, "health:"+k+":"+at.Format(time.RFC3339Nano), "health", at, "", k+" "+state, map[string]string{"object": names[k], "from": prev, "to": state}, "health")
		if m.Alert == nil {
			continue
		}
		key := "pangolin:" + conn.ID + ":" + k
		if bad {
			_ = m.Alert(ctx, key, envs[k], names[k]+" is "+state, fmt.Sprintf("%s in Pangolin %s (%s) is %s.", names[k], conn.Name, conn.OrgID, state), true)
		} else {
			_ = m.Alert(ctx, key, envs[k], names[k]+" is "+state, fmt.Sprintf("%s in Pangolin %s is %s again.", names[k], conn.Name, state), false)
		}
	}
	state, _ := json.Marshal(now)
	_, err = m.DB.Exec(ctx, `UPDATE pangolin_connections SET health_state=$2 WHERE id::text=$1`, conn.ID, state)
	return err
}

// pruneEvents drops events past the connection's retention.
func (m *Module) pruneEvents(ctx context.Context) {
	_, _ = m.DB.Exec(ctx, `DELETE FROM pangolin_events e USING pangolin_connections c WHERE e.connection_id=c.id AND e.at<now()-make_interval(days=>c.events_retention_days)`)
}

func (m *Module) eventsStatus(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var s EventStatus
	var hash string
	var profile []byte
	err := m.DB.QueryRow(r.Context(), `SELECT stream_token_hash,streamed_at,events_polled_at,events_cursor,events_note,events_retention_days,profile FROM pangolin_connections WHERE id::text=$1`, r.PathValue("id")).
		Scan(&hash, &s.StreamedAt, &s.PolledAt, &s.Cursor, &s.Note, &s.RetentionDays, &profile)
	if err != nil {
		platform.Error(w, 404, "Pangolin connection not found")
		return
	}
	var p Profile
	_ = json.Unmarshal(profile, &p)
	s.Streaming = hash != ""
	s.Polling = "available"
	if err := p.Require("actionLogs", "Reading the action log"); err != nil {
		s.Polling = "unavailable"
	}
	latest := s.PolledAt
	if s.StreamedAt != nil && (latest == nil || s.StreamedAt.After(*latest)) {
		latest = s.StreamedAt
	}
	s.Stale = latest == nil || time.Since(*latest) > StaleAfter
	s.Events = []Event{}
	rows, err := m.DB.Query(r.Context(), `SELECT kind,at,actor,action,detail,source FROM pangolin_events WHERE connection_id::text=$1 ORDER BY at DESC LIMIT 200`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load events")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var e Event
		if rows.Scan(&e.Kind, &e.At, &e.Actor, &e.Action, &e.Detail, &e.Source) == nil {
			s.Events = append(s.Events, e)
		}
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveRetention(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		RetentionDays int `json:"retentionDays"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.RetentionDays < 1 || in.RetentionDays > 3650 {
		platform.Error(w, 400, "Keep events 1 to 3650 days")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE pangolin_connections SET events_retention_days=$2 WHERE id::text=$1`, r.PathValue("id"), in.RetentionDays)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Pangolin connection not found")
		return
	}
	m.pruneEvents(r.Context())
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// FollowEvents polls events and follows health for a connection, as each
// import does.
func (m *Module) FollowEvents(ctx context.Context, id string) error {
	c, conn, err := m.Connect(ctx, id)
	if err != nil {
		return err
	}
	if err := m.health(ctx, conn); err != nil {
		return err
	}
	if err := m.pollEvents(ctx, c, conn); err != nil {
		return err
	}
	m.pruneEvents(ctx)
	return nil
}
