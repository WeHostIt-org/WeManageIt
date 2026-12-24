package plugins

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Events (API 4): a plugin declares what happens in its service (events)
// and where Core learns of it (sources): a read handler polled on an
// interval with a cursor, or a webhook whose requests Core authenticates
// with a secret it keeps before the handler runs. Core records each
// event once, raises or resolves the alert an event type declares, starts
// the triggers that listen for it, and writes it to Activity.

const eventsSchema = `CREATE TABLE IF NOT EXISTS plugin_event_sources(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,connection text NOT NULL,source text NOT NULL,
 secret text NOT NULL DEFAULT '',cursor jsonb,last_at timestamptz NOT NULL DEFAULT '-infinity',ok boolean,error text NOT NULL DEFAULT '',events bigint NOT NULL DEFAULT 0,
 last_event_at timestamptz,rejected bigint NOT NULL DEFAULT 0,last_rejected_at timestamptz,PRIMARY KEY(plugin,connection,source));
CREATE TABLE IF NOT EXISTS plugin_events(id uuid PRIMARY KEY,plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,connection text NOT NULL,source text NOT NULL,
 type text NOT NULL,key text NOT NULL DEFAULT '',dedupe text NOT NULL DEFAULT '',title text NOT NULL DEFAULT '',resolve boolean NOT NULL DEFAULT false,data jsonb,
 outcome text NOT NULL DEFAULT '',at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX IF NOT EXISTS plugin_events_dedupe ON plugin_events(plugin,connection,dedupe) WHERE dedupe<>'';
CREATE INDEX IF NOT EXISTS plugin_events_at ON plugin_events(plugin,at DESC);
ALTER TABLE plugin_events ADD COLUMN IF NOT EXISTS change_area text NOT NULL DEFAULT '';
ALTER TABLE plugin_events ADD COLUMN IF NOT EXISTS change_object text NOT NULL DEFAULT '';
ALTER TABLE plugin_events ADD COLUMN IF NOT EXISTS change_actor text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS plugin_events_changes ON plugin_events(at DESC,id DESC) WHERE change_area<>'';`

// Limits of what a source returns.
const (
	maxEvents     = 100
	maxEventData  = 64 << 10
	eventsKeptFor = 30 * 24 * time.Hour
)

// FiredEvent is an event as triggers receive it.
type FiredEvent struct {
	Plugin         string          `json:"plugin"`
	PluginName     string          `json:"pluginName"`
	Connection     string          `json:"connection"`
	ConnectionName string          `json:"connectionName"`
	Source         string          `json:"source"`
	Event          string          `json:"event"`
	Label          string          `json:"label"`
	ID             string          `json:"id"`
	Key            string          `json:"key"`
	Title          string          `json:"title"`
	Message        string          `json:"message"`
	Resolve        bool            `json:"resolve"`
	Data           json.RawMessage `json:"data"`
	At             time.Time       `json:"at"`
}

// incoming is an event as a handler returns it.
type incoming struct {
	// API 6: resource, asset, cause, scope and labels (incidents6.go).
	incidentFields
	Type          string          `json:"type"`
	ID            string          `json:"id"`
	Key           string          `json:"key"`
	Title         string          `json:"title"`
	Message       string          `json:"message"`
	EnvironmentID string          `json:"environmentId"`
	Resolve       bool            `json:"resolve"`
	Data          json.RawMessage `json:"data"`
	// Actor is who made the change in the service (API 18, event types with
	// change).
	Actor string `json:"actor"`
}

// changeOf is what an event adds to the change timeline (API 18): its
// area, the Server it names and who made it. Never the event's data. A
// Server is named as alerts name one, so a workspace's connection, whose
// data comes from the workspace, names none.
func (m *Module) changeOf(ctx context.Context, p *Installed, conn string, decl pluginkit.Event, e incoming) (area, object, actor string) {
	if decl.Change == nil || p.Manifest.API < 18 {
		return "", "", ""
	}
	at := Alert{EnvironmentID: e.EnvironmentID}
	owner, _ := m.connectionOwner(ctx, p.ID, conn)
	if m.place(ctx, invocation{Plugin: &p.Manifest, Connection: conn, Owner: owner}, e.incidentFields, &at) == nil && at.EnvironmentID != "" {
		object = "environment:" + at.EnvironmentID
	}
	return decl.Change.Area, object, e.Actor
}

// sourceResult is what a source's handler returns.
type sourceResult struct {
	Events []incoming      `json:"events"`
	Cursor json.RawMessage `json:"cursor"`
	// More asks Core to poll again at once (API 6).
	More   bool             `json:"more"`
	Status int              `json:"status"`
	Body   *json.RawMessage `json:"body"`
}

func (m *Module) registerEvents(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/plugins/{id}/sources", m.listSources)
	mux.HandleFunc("POST /api/plugins/{id}/sources/{source}/secret", m.rotateSecret)
	mux.HandleFunc("GET /api/plugins/{id}/events", m.listEvents)
}

// eventAlertKey keeps an event's alert apart per type, connection and key.
func eventAlertKey(plugin, event, conn, key string) string {
	return alertKey(plugin, "event:"+event+":"+conn+":"+key)
}

// RecordEvents records what a source reported: each event once (by its
// id), with its alert and triggers. It returns how many were new and
// what was wrong with the rest.
func (m *Module) RecordEvents(ctx context.Context, p *Installed, conn, source string, events []incoming) (int, []string) {
	if len(events) > maxEvents {
		return 0, []string{fmt.Sprintf("A source returns at most %d events at a time", maxEvents)}
	}
	connName := m.connectionName(ctx, p, conn)
	accepted := 0
	problems := []string{}
	for _, e := range events {
		decl, ok := p.Manifest.Event(e.Type)
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("event type %q is not declared", e.Type))
			continue
		case len(e.ID) > 200 || len(e.Key) > 200 || len(e.Title) > 200 || len(e.Message) > 2000 || len(e.EnvironmentID) > 64:
			problems = append(problems, e.Type+": id, key and title are up to 200 characters, a message up to 2000")
			continue
		case len(e.Data) > maxEventData:
			problems = append(problems, e.Type+": data is up to 64 KiB")
			continue
		case len(e.Actor) > 120:
			problems = append(problems, e.Type+": actor is up to 120 characters")
			continue
		}
		if len(e.Data) == 0 || string(e.Data) == "null" {
			e.Data = json.RawMessage(`{}`)
		}
		if e.Title == "" {
			e.Title = decl.Label
			if e.Key != "" {
				e.Title += ": " + e.Key
			}
		}
		id := platform.ID()
		area, object, actor := m.changeOf(ctx, p, conn, decl, e)
		tag, err := m.DB.Exec(ctx, `INSERT INTO plugin_events(id,plugin,connection,source,type,key,dedupe,title,resolve,data,change_area,change_object,change_actor) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
 ON CONFLICT (plugin,connection,dedupe) WHERE dedupe<>'' DO NOTHING`, id, p.ID, conn, source, e.Type, e.Key, e.ID, e.Title, e.Resolve, e.Data, area, object, actor)
		if err != nil {
			problems = append(problems, e.Type+": "+err.Error())
			continue
		}
		if tag.RowsAffected() == 0 {
			continue // seen before
		}
		accepted++
		var done []string
		if decl.Alert != nil && m.Host.Raise != nil && m.Host.Resolve != nil {
			key := eventAlertKey(p.ID, e.Type, conn, e.Key)
			// API 5 may read the level from the event's data, or raise none.
			level := decl.Alert.LevelFor(e.Data)
			switch {
			case e.Resolve:
				err = m.Host.Resolve(ctx, key, e.Message)
				done = append(done, "alert resolved")
			case level == "":
				done = append(done, "no alert at this level")
			default:
				alert := Alert{Key: key, Type: e.Type, Title: e.Title, Message: e.Message, EnvironmentID: e.EnvironmentID, Level: level}
				owner, _ := m.connectionOwner(ctx, p.ID, conn)
				if err = m.place(ctx, invocation{Plugin: &p.Manifest, Connection: conn, Owner: owner}, e.incidentFields, &alert); err == nil {
					err = m.Host.Raise(ctx, p.ID, alert)
				}
				done = append(done, level+" alert raised")
			}
			if err != nil {
				done[len(done)-1] = "alert failed: " + err.Error()
			}
		}
		if m.Host.Fire != nil {
			n, err := m.Host.Fire(ctx, FiredEvent{Plugin: p.ID, PluginName: p.Manifest.Name, Connection: conn, ConnectionName: connName, Source: source, Event: e.Type,
				Label: decl.Label, ID: e.ID, Key: e.Key, Title: e.Title, Message: e.Message, Resolve: e.Resolve, Data: e.Data, At: time.Now().UTC()})
			switch {
			case err != nil:
				done = append(done, "triggers failed: "+err.Error())
			case n > 0:
				done = append(done, fmt.Sprintf("%d trigger%s started", n, map[bool]string{true: "", false: "s"}[n == 1]))
			}
		}
		outcome := strings.Join(done, "; ")
		if outcome == "" {
			outcome = "recorded"
		}
		if len(outcome) > 300 {
			outcome = outcome[:300]
		}
		_, _ = m.DB.Exec(ctx, `UPDATE plugin_events SET outcome=$2 WHERE id=$1`, id, outcome)
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: p.ID, Action: "plugin.event", Resource: p.ID + "/" + e.Type, Outcome: outcome,
			Details: map[string]any{"source": source, "connection": connName, "key": e.Key, "id": e.ID, "title": e.Title}})
	}
	if accepted > 0 {
		_, _ = m.DB.Exec(ctx, `INSERT INTO plugin_event_sources(plugin,connection,source,events,last_event_at) VALUES($1,$2,$3,$4,now())
 ON CONFLICT (plugin,connection,source) DO UPDATE SET events=plugin_event_sources.events+$4,last_event_at=now()`, p.ID, conn, source, accepted)
	}
	return accepted, problems
}

// connectionName names a connection for people: its name, or the
// plugin's for a plugin with one.
func (m *Module) connectionName(ctx context.Context, p *Installed, conn string) string {
	if conn == "" {
		return p.Manifest.Name
	}
	var name string
	if m.DB.QueryRow(ctx, `SELECT name FROM plugin_connections WHERE plugin=$1 AND id::text=$2`, p.ID, conn).Scan(&name) != nil {
		return conn
	}
	return name
}

// poll runs a polling source for one connection once its interval has
// passed; several Core replicas claim each interval once.
func (m *Module) poll(ctx context.Context, running *sync.Map, p *Installed, conn string, s pluginkit.Source) {
	key := p.ID + "/" + conn + "/source:" + s.ID
	if _, busy := running.LoadOrStore(key, true); busy {
		return
	}
	_, _ = m.DB.Exec(ctx, `INSERT INTO plugin_event_sources(plugin,connection,source) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, p.ID, conn, s.ID)
	var cursor json.RawMessage
	err := m.DB.QueryRow(ctx, `UPDATE plugin_event_sources SET last_at=now() WHERE plugin=$1 AND connection=$2 AND source=$3 AND last_at <= now()-make_interval(secs => $4)
 RETURNING cursor`, p.ID, conn, s.ID, s.Interval().Seconds()).Scan(&cursor)
	if err != nil {
		running.Delete(key)
		return
	}
	go func() {
		defer running.Delete(key)
		var logs strings.Builder
		args := map[string]any{"cursor": nil}
		if len(cursor) > 0 {
			args["cursor"] = cursor
		}
		msg := ""
		// API 6 (item 50): a poll returning more: true runs again at once
		// with its new cursor, up to 10 times per tick.
		for round := 0; round < 10; round++ {
			res, err := m.Run(withInvocation(ctx, invocation{Connection: conn, Log: &logs, Background: "poll"}), p.ID, s.Poll, args)
			var out sourceResult
			switch {
			case err != nil:
				msg = err.Error()
			case res.Error != "":
				msg = res.Error
			case json.Unmarshal(res.Result, &out) != nil:
				msg = "The poll handler must return {events, cursor}"
			}
			if msg != "" {
				break
			}
			_, problems := m.RecordEvents(context.WithoutCancel(ctx), p, conn, s.ID, out.Events)
			msg = strings.Join(problems, "; ")
			if len(out.Cursor) > 0 && string(out.Cursor) != "null" && len(out.Cursor) <= 4096 {
				_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE plugin_event_sources SET cursor=$4 WHERE plugin=$1 AND connection=$2 AND source=$3`, p.ID, conn, s.ID, out.Cursor)
				args["cursor"] = out.Cursor
			}
			if !out.More || p.Manifest.API < 6 || msg != "" || ctx.Err() != nil {
				break
			}
		}
		if msg != "" && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Plugin: event source failed", "plugin", p.ID, "source", s.ID, "error", msg)
		}
		if len(msg) > 500 {
			msg = msg[:500]
		}
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE plugin_event_sources SET ok=$4,error=$5 WHERE plugin=$1 AND connection=$2 AND source=$3`, p.ID, conn, s.ID, msg == "", msg)
	}()
}

// pruneEvents forgets events after 30 days; their audit entries stay.
func (m *Module) pruneEvents(ctx context.Context) {
	_, _ = m.DB.Exec(ctx, `DELETE FROM plugin_events WHERE at < now() - make_interval(secs => $1)`, eventsKeptFor.Seconds())
}

// webhookURL is a webhook source's public address for a connection.
func (m *Module) webhookURL(ctx context.Context, plugin, source, conn string) string {
	if conn == "" {
		conn = "default"
	}
	base := ""
	if m.Host.PublicURL != nil {
		base = strings.TrimRight(m.Host.PublicURL(ctx), "/")
	}
	return base + "/hooks/plugin-events/" + plugin + "/" + source + "/" + conn
}

// webhook receives a service's request for a webhook source: Core checks
// the secret, then the handler turns the request into events.
func (m *Module) webhook(w http.ResponseWriter, r *http.Request) {
	notFound := func() { platform.Error(w, 404, "Not found") }
	p, _, err := m.Plugin(r.Context(), r.PathValue("plugin"))
	if err != nil {
		// A retired plugin's webhook address keeps working while Core does
		// its work, so the service sending to it needs no change.
		if b, ok := m.builtin(r.Context(), r.PathValue("plugin")); ok && b.Webhook != nil {
			b.Webhook(w, r, r.PathValue("source"), r.PathValue("conn"))
			return
		}
	}
	if err != nil || p.Manifest.API < 4 {
		notFound()
		return
	}
	s, ok := p.Manifest.Source(r.PathValue("source"))
	conn := r.PathValue("conn")
	if conn == "default" {
		conn = ""
	}
	if !ok || s.Webhook == nil || (conn == "") == p.Manifest.Connection.Multiple {
		notFound()
		return
	}
	var sealed string
	if m.DB.QueryRow(r.Context(), `SELECT secret FROM plugin_event_sources WHERE plugin=$1 AND connection=$2 AND source=$3`, p.ID, conn, s.ID).Scan(&sealed) != nil || sealed == "" {
		notFound() // no secret yet: the webhook is not set up
		return
	}
	secret, err := m.Vault.Open(sealed)
	if err != nil {
		platform.Error(w, 500, "The webhook's secret could not be read")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		platform.Error(w, 413, "Webhook bodies are up to 1 MiB")
		return
	}
	if !verifyWebhook(s.Webhook, secret, r, body) {
		m.rejected(r, &p, conn, s.ID)
		platform.Error(w, 401, "The request is not signed with this webhook's secret")
		return
	}
	select {
	case hookSlots <- struct{}{}:
		defer func() { <-hookSlots }()
	default:
		w.Header().Set("Retry-After", "5")
		platform.Error(w, 503, "Busy; try again")
		return
	}
	headers := map[string]string{}
	for k, v := range r.Header {
		lower := strings.ToLower(k)
		// The secret stays in Core: the handler never sees it.
		if lower == "cookie" || (s.Webhook.Verify == "token" && lower == strings.ToLower(tokenHeader(s.Webhook))) {
			continue
		}
		headers[lower] = strings.Join(v, ", ")
	}
	ctx := withInvocation(r.Context(), invocation{Connection: conn, Uncounted: true})
	res, err := m.Run(ctx, p.ID, s.Webhook.Handler, map[string]any{"body": string(body), "headers": headers, "address": platform.ClientAddress(r)})
	var out sourceResult
	switch {
	case err != nil:
		platform.Error(w, 503, "The plugin cannot take this request now")
		return
	case res.Error != "":
		platform.Error(w, 400, res.Error)
		return
	case json.Unmarshal(res.Result, &out) != nil:
		platform.Error(w, 500, "The plugin's webhook handler must return {events}")
		return
	}
	accepted, problems := m.RecordEvents(context.WithoutCancel(r.Context()), &p, conn, s.ID, out.Events)
	msg := strings.Join(problems, "; ")
	if len(msg) > 500 {
		msg = msg[:500]
	}
	_, _ = m.DB.Exec(context.WithoutCancel(r.Context()), `UPDATE plugin_event_sources SET last_at=now(),ok=$4,error=$5 WHERE plugin=$1 AND connection=$2 AND source=$3`, p.ID, conn, s.ID, msg == "", msg)
	if out.Status >= 200 && out.Status < 600 && out.Body != nil {
		platform.JSON(w, out.Status, out.Body)
		return
	}
	status := 200
	if out.Status >= 200 && out.Status < 300 {
		status = out.Status
	}
	platform.JSON(w, status, map[string]any{"accepted": accepted, "problems": problems})
}

func tokenHeader(h *pluginkit.Webhook) string {
	if h.Header == "" {
		return "Authorization"
	}
	return h.Header
}

// verifyWebhook checks that the request knows the secret, in constant
// time.
func verifyWebhook(h *pluginkit.Webhook, secret string, r *http.Request, body []byte) bool {
	switch h.Verify {
	case "hmac-sha256":
		got := strings.TrimSpace(r.Header.Get(h.Header))
		if h.Prefix != "" {
			if !strings.HasPrefix(got, h.Prefix) {
				return false
			}
			got = strings.TrimPrefix(got, h.Prefix)
		} else {
			got = strings.TrimPrefix(strings.TrimPrefix(got, "sha256="), "SHA256=")
		}
		return signatureMatches(h.Encoding, got, secret, body)
	case "hmac-sha1":
		// Taiga signs its webhooks with HMAC-SHA1.
		got := strings.TrimSpace(r.Header.Get(h.Header))
		if h.Prefix != "" {
			if !strings.HasPrefix(got, h.Prefix) {
				return false
			}
			got = strings.TrimPrefix(got, h.Prefix)
		} else {
			got = strings.TrimPrefix(strings.TrimPrefix(got, "sha1="), "SHA1=")
		}
		return macMatches(sha1.New, h.Encoding, got, secret, body)
	case "timestamped-hmac-sha256":
		return verifyTimestamped(h, secret, r.Header.Get(h.Header), body, time.Now())
	case "token":
		got := strings.TrimSpace(r.Header.Get(tokenHeader(h)))
		if strings.EqualFold(tokenHeader(h), "Authorization") {
			if len(got) < 7 || !strings.EqualFold(got[:7], "Bearer ") {
				return false
			}
			got = got[7:]
		}
		return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(secret)) == 1
	case "query":
		got := r.URL.Query().Get("token")
		return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(secret)) == 1
	}
	return false
}

// rejected counts a request without the secret, and writes it to Activity
// at most once a minute per source.
func (m *Module) rejected(r *http.Request, p *Installed, conn, source string) {
	var first bool
	err := m.DB.QueryRow(r.Context(), `UPDATE plugin_event_sources SET rejected=rejected+1,
 last_rejected_at=CASE WHEN last_rejected_at IS NULL OR last_rejected_at < now()-interval '1 minute' THEN now() ELSE last_rejected_at END
 WHERE plugin=$1 AND connection=$2 AND source=$3 RETURNING last_rejected_at > now()-interval '1 second'`, p.ID, conn, source).Scan(&first)
	if err == nil && first {
		_ = platform.WriteAudit(r.Context(), m.DB, platform.AuditEntry{Actor: platform.ClientAddress(r), Action: "plugin.webhook.rejected", Resource: p.ID + "/" + source,
			Outcome: "denied: not signed with the webhook's secret", Details: map[string]any{"connection": m.connectionName(r.Context(), p, conn)}})
	}
}

// SourceState is an event source for one connection, for the plugin page.
type SourceState struct {
	Source         string     `json:"source"`
	Label          string     `json:"label"`
	Kind           string     `json:"kind"`
	Every          string     `json:"every,omitempty"`
	Verify         string     `json:"verify,omitempty"`
	Header         string     `json:"header,omitempty"`
	Connection     string     `json:"connection"`
	ConnectionName string     `json:"connectionName"`
	URL            string     `json:"url,omitempty"`
	SecretSet      bool       `json:"secretSet"`
	LastAt         *time.Time `json:"lastAt"`
	OK             *bool      `json:"ok"`
	Error          string     `json:"error"`
	Events         int64      `json:"events"`
	LastEventAt    *time.Time `json:"lastEventAt"`
	Rejected       int64      `json:"rejected"`
	LastRejectedAt *time.Time `json:"lastRejectedAt"`
}

func (m *Module) listSources(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	conns, err := m.connectionRefs(r.Context(), &p)
	if err != nil {
		platform.Error(w, 500, "Could not load the connections")
		return
	}
	out := []SourceState{}
	for _, s := range p.Manifest.Sources {
		for _, c := range conns {
			st := SourceState{Source: s.ID, Label: s.Label, Kind: "poll", Every: s.Every, Connection: c.ID, ConnectionName: c.Name}
			if st.Label == "" {
				st.Label = s.ID
			}
			if s.Webhook != nil {
				st.Kind, st.Every, st.Verify, st.URL = "webhook", "", s.Webhook.Verify, m.webhookURL(r.Context(), p.ID, s.ID, c.ID)
				if s.Webhook.Verify == "token" {
					st.Header = tokenHeader(s.Webhook)
				} else {
					st.Header = s.Webhook.Header
				}
			}
			var secret string
			_ = m.DB.QueryRow(r.Context(), `SELECT secret,NULLIF(last_at,'-infinity'),ok,error,events,last_event_at,rejected,last_rejected_at FROM plugin_event_sources
 WHERE plugin=$1 AND connection=$2 AND source=$3`, p.ID, c.ID, s.ID).Scan(&secret, &st.LastAt, &st.OK, &st.Error, &st.Events, &st.LastEventAt, &st.Rejected, &st.LastRejectedAt)
			st.SecretSet = secret != ""
			out = append(out, st)
		}
	}
	platform.JSON(w, 200, out)
}

// connectionRefs lists the connections events run for: every named
// connection, or the plugin's one.
func (m *Module) connectionRefs(ctx context.Context, p *Installed) ([]ConnectionRef, error) {
	if !p.Manifest.Connection.Multiple {
		return []ConnectionRef{{Name: p.Manifest.Name}}, nil
	}
	list, _, err := m.Connections(ctx, p)
	out := []ConnectionRef{}
	for _, c := range list {
		out = append(out, ConnectionRef{ID: c.ID, Name: c.Name})
	}
	return out, err
}

// SecretInput names the connection whose webhook secret to replace.
type SecretInput struct {
	Connection string `json:"connection"`
}

// WebhookSecret is a new webhook secret, shown once.
type WebhookSecret struct {
	Secret string `json:"secret"`
	URL    string `json:"url"`
}

// rotateSecret makes a new secret for a webhook source, replacing the
// old one at once. It is returned once, to paste into the service.
func (m *Module) rotateSecret(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SecretInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	s, ok := p.Manifest.Source(r.PathValue("source"))
	if !ok || s.Webhook == nil || p.Manifest.API < 4 {
		platform.Error(w, 404, p.Manifest.Name+" has no webhook "+strconv.Quote(r.PathValue("source")))
		return
	}
	if p.Manifest.Connection.Multiple {
		if _, _, err := m.connectionValues(r.Context(), &p, in.Connection); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	} else if in.Connection != "" {
		platform.Error(w, 400, p.Manifest.Name+" has one connection")
		return
	}
	if m.Host.StepUp != nil && !m.Host.StepUp(w, r) {
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		platform.Error(w, 500, "Could not make a secret")
		return
	}
	secret := hex.EncodeToString(raw)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO plugin_event_sources(plugin,connection,source,secret) VALUES($1,$2,$3,$4)
 ON CONFLICT (plugin,connection,source) DO UPDATE SET secret=EXCLUDED.secret`, p.ID, in.Connection, s.ID, m.Vault.Seal(secret)); err != nil {
		platform.Error(w, 500, "Could not save the secret")
		return
	}
	platform.Audit(m.DB, r, "plugin.webhook.secret", p.ID+"/"+s.ID, "success; "+m.connectionName(r.Context(), &p, in.Connection))
	platform.JSON(w, 200, WebhookSecret{Secret: secret, URL: m.webhookURL(r.Context(), p.ID, s.ID, in.Connection)})
}

// RecordedEvent is an event as recorded, for the plugin page.
type RecordedEvent struct {
	ID             string          `json:"id"`
	Connection     string          `json:"connection"`
	ConnectionName string          `json:"connectionName"`
	Source         string          `json:"source"`
	Type           string          `json:"type"`
	Label          string          `json:"label"`
	Key            string          `json:"key"`
	Title          string          `json:"title"`
	Resolve        bool            `json:"resolve"`
	Data           json.RawMessage `json:"data"`
	Outcome        string          `json:"outcome"`
	At             time.Time       `json:"at"`
}

func (m *Module) listEvents(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	out, err := m.Events(r.Context(), &p, limit)
	if err != nil {
		platform.Error(w, 500, "Could not load events")
		return
	}
	platform.JSON(w, 200, out)
}

// Events lists a plugin's latest events.
func (m *Module) Events(ctx context.Context, p *Installed, limit int) ([]RecordedEvent, error) {
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.connection,COALESCE(c.name,''),e.source,e.type,e.key,e.title,e.resolve,COALESCE(e.data,'{}'),e.outcome,e.at
 FROM plugin_events e LEFT JOIN plugin_connections c ON c.id::text=e.connection AND c.plugin=e.plugin WHERE e.plugin=$1 ORDER BY e.at DESC LIMIT $2`, p.ID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RecordedEvent{}
	for rows.Next() {
		var e RecordedEvent
		if err := rows.Scan(&e.ID, &e.Connection, &e.ConnectionName, &e.Source, &e.Type, &e.Key, &e.Title, &e.Resolve, &e.Data, &e.Outcome, &e.At); err != nil {
			return nil, err
		}
		if e.ConnectionName == "" {
			e.ConnectionName = p.Manifest.Name
		}
		e.Label = e.Type
		if d, ok := p.Manifest.Event(e.Type); ok {
			e.Label = d.Label
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

var errNoEvent = errors.New("That plugin does not report this event")

// CheckEvent says whether an installed plugin declares an event, for
// triggers that listen for it.
func (m *Module) CheckEvent(ctx context.Context, plugin, event string) error {
	p, _, err := m.Plugin(ctx, plugin)
	if err != nil {
		b, ok := m.builtin(ctx, plugin)
		if !ok {
			return err
		}
		p = *builtinInstalled(plugin, b)
	}
	if _, ok := p.Manifest.Event(event); !ok || p.Manifest.API < 4 {
		return errNoEvent
	}
	return nil
}

// signatureMatches checks an HMAC-SHA256 signature of body, hex or (API 6)
// base64.
func signatureMatches(encoding, got, secret string, body []byte) bool {
	return macMatches(sha256.New, encoding, got, secret, body)
}

// macMatches checks an HMAC signature of body made with hash.
func macMatches(hash func() hash.Hash, encoding, got, secret string, body []byte) bool {
	var sig []byte
	var err error
	if encoding == "base64" {
		sig, err = base64.StdEncoding.DecodeString(got)
	} else {
		sig, err = hex.DecodeString(got)
	}
	if err != nil {
		return false
	}
	mac := hmac.New(hash, []byte(secret))
	mac.Write(body)
	return hmac.Equal(sig, mac.Sum(nil))
}

// verifyTimestamped checks a Stripe-style signature (API 6): the header,
// in the manifest's format ("t={t},v1={sig}" by default), signs
// "{t}.{body}"; t must be within five minutes.
func verifyTimestamped(h *pluginkit.Webhook, secret, header string, body []byte, now time.Time) bool {
	format := h.Format
	if format == "" {
		format = "t={t},v1={sig}"
	}
	tKey, _, _ := strings.Cut(format, "{t}")
	tKey = tKey[strings.LastIndexAny(tKey, ",;")+1:]
	sigPart := format[strings.Index(format, "{t}")+3:]
	sigKey, _, _ := strings.Cut(sigPart, "{sig}")
	sigKey = strings.TrimLeft(sigKey, ",; ")
	var ts, sig string
	for _, part := range strings.FieldsFunc(header, func(r rune) bool { return r == ',' || r == ';' }) {
		part = strings.TrimSpace(part)
		switch {
		case tKey != "" && strings.HasPrefix(part, tKey):
			ts = strings.TrimPrefix(part, tKey)
		case sigKey != "" && strings.HasPrefix(part, sigKey) && sig == "":
			sig = strings.TrimPrefix(part, sigKey)
		}
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || sig == "" {
		return false
	}
	if d := now.Sub(time.Unix(sec, 0)); d > 5*time.Minute || d < -5*time.Minute {
		return false
	}
	return signatureMatches(h.Encoding, strings.TrimPrefix(sig, h.Prefix), secret, append([]byte(ts+"."), body...))
}
