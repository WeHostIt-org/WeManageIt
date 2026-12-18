package proxmox

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// What WeManageIt learns from a backup server: a health poll every five
// minutes over jobs, client backups, datastores and the certificate, and
// the server's own notifications sent to a webhook (PBS 3.3 and later).
// Each condition raises one alert keyed by what it is about and resolves
// it when it clears. Alerts, events and triggers keep the retired plugin's
// names (wemanageit.pbs), so silences, incident rules, Plugin event
// triggers and Flows made for it keep working.

// PBSPlugin is the retired plugin's ID.
const PBSPlugin = "wemanageit.pbs"

// PBSFired is an event as triggers and Flows receive it.
type PBSFired struct {
	Connection     string
	ConnectionName string
	Source         string
	Event          string
	Label          string
	ID             string
	Key            string
	Title          string
	Message        string
	Resolve        bool
	Data           json.RawMessage
	At             time.Time
}

// pbsEvent is one condition a source reports.
type pbsEvent struct {
	Type, ID, Key, Title, Message string
	Resolve                       bool
	Data                          map[string]any
}

// pbsEventTypes are the events, their labels and alert levels ("" raises
// no alert).
var pbsEventTypes = map[string][2]string{
	"jobFailed":            {"A verify, prune, sync or garbage collection job failed", "warning"},
	"backupFailed":         {"A backup to PBS failed", "warning"},
	"datastoreSpace":       {"A datastore is over 85% full", "warning"},
	"datastoreUnavailable": {"A datastore is unavailable", "critical"},
	"certificateExpiring":  {"PBS's certificate expires within three weeks", "warning"},
	"notificationError":    {"PBS sent an error notification", "warning"},
	"notification":         {"PBS sent a notification", ""},
}

// pbsAlertKey is the key the plugin gave an event's alert.
func pbsAlertKey(event, conn, key string) string {
	return "plugin:" + PBSPlugin + ":event:" + event + ":" + conn + ":" + key
}

// pbsHealth reads what changed since the last poll (epoch seconds; 0 is an
// hour ago) and returns the events and the next cursor. complete is false
// when any read failed: the cursor then stays where it was, so nothing
// between is missed.
func pbsHealth(ctx context.Context, c *pbsClient, since int64, now time.Time) (events []pbsEvent, next int64, complete bool) {
	unix := now.Unix()
	if since <= 0 {
		since = unix - 3600
	}
	events = []pbsEvent{}
	complete = true
	list := func(p string, params map[string]any) []row {
		rows, err := c.list(ctx, p, params)
		if err != nil {
			complete = false
			return nil
		}
		return rows
	}
	// Jobs: a failed last run raises; a later good run resolves.
	for _, kind := range []string{"verify", "prune", "sync"} {
		for _, j := range list("/admin/"+kind, nil) {
			state := runState(j)
			if state == "never" || state == "running" {
				continue
			}
			failed := state == "failed"
			key := "job:" + kind + ":" + str(j["id"])
			e := pbsEvent{Type: "jobFailed", ID: fmt.Sprintf("%s:%s:%d", key, okOr(failed), int64(numOr(j["last-run-endtime"], 0))), Key: key,
				Title: fmt.Sprintf("The %s job %s ran again", kind, str(j["id"])), Resolve: !failed,
				Data: map[string]any{"kind": kind, "job": str(j["id"]), "store": str(j["store"]), "state": str(j["last-run-state"]), "task": str(j["last-run-upid"])}}
			if failed {
				e.Title, e.Message = fmt.Sprintf("The %s job %s failed on %s", kind, str(j["id"]), str(j["store"])), str(j["last-run-state"])
			}
			events = append(events, e)
		}
	}
	for _, g := range list("/admin/gc", nil) {
		state := runState(g)
		if state == "never" || state == "running" {
			continue
		}
		failed := state == "failed"
		key := "job:gc:" + str(g["store"])
		e := pbsEvent{Type: "jobFailed", ID: fmt.Sprintf("%s:%s:%d", key, okOr(failed), int64(numOr(g["last-run-endtime"], 0))), Key: key,
			Title: "Garbage collection ran again on " + str(g["store"]), Resolve: !failed,
			Data: map[string]any{"kind": "gc", "job": str(g["store"]), "store": str(g["store"]), "state": str(g["last-run-state"]), "task": str(g["last-run-upid"])}}
		if failed {
			e.Title, e.Message = "Garbage collection failed on "+str(g["store"]), str(g["last-run-state"])
		}
		events = append(events, e)
	}
	// Backups clients sent: a failed one raises for its group, the next
	// good one resolves.
	// Every task since the cursor, 500 a page.
	var tasks []row
	for start := 0; start < 20*taskPage; start += taskPage {
		page := list(pbsNode+"/tasks", map[string]any{"since": since, "typefilter": "backup", "limit": taskPage, "start": start})
		tasks = append(tasks, page...)
		if len(page) < taskPage {
			break
		}
		if start+taskPage >= 20*taskPage {
			// More than 10,000 backups since the last poll: the rest are
			// read next time.
			complete = false
		}
	}
	for i := len(tasks) - 1; i >= 0; i-- {
		t := tasks[i]
		state := taskState(t)
		if state == "running" {
			continue
		}
		failed := state == "failed"
		tg := target(t["worker_id"])
		e := pbsEvent{Type: "backupFailed", ID: "task:" + str(t["upid"]), Key: "backup:" + tg, Title: "A backup of " + tg + " succeeded", Resolve: !failed,
			Data: map[string]any{"target": tg, "task": str(t["upid"]), "status": str(t["status"]), "user": str(t["user"]), "at": iso(t["starttime"])}}
		if failed {
			e.Title, e.Message = "A backup of "+tg+" failed", str(t["status"])
		}
		events = append(events, e)
	}
	// Datastores: short on space (from 85% used), and unavailable.
	for _, u := range list("/status/datastore-usage", nil) {
		store := str(u["store"])
		used, total := num(u["used"]), num(u["total"])
		if used != nil && total != nil && *total > 0 {
			pct := int(math.Round(*used / *total * 100))
			full := pct >= spaceWarn
			step := "ok"
			if full {
				step = fmt.Sprint(pct / 5 * 5)
			}
			e := pbsEvent{Type: "datastoreSpace", ID: "space:" + store + ":" + step, Key: "space:" + store,
				Title: fmt.Sprintf("%s has space again (%d%% used)", store, pct), Resolve: !full,
				Data: map[string]any{"store": store, "usedPercent": pct, "used": *used, "total": *total, "fullBy": iso(u["estimated-full-date"])}}
			if full {
				e.Title = fmt.Sprintf("%s is %d%% full", store, pct)
				if by := iso(u["estimated-full-date"]); by != nil {
					e.Message = fmt.Sprintf("PBS estimates it full by %s", by)
				}
			}
			events = append(events, e)
		}
		errText := str(u["error"])
		down := errText != "" || str(u["mount-status"]) == "notmounted"
		state := "ok"
		if down {
			state = errText
			if state == "" {
				state = "notmounted"
			}
		}
		e := pbsEvent{Type: "datastoreUnavailable", ID: "down:" + store + ":" + truncate(state, 120), Key: "down:" + store, Title: store + " is available again",
			Resolve: !down, Data: map[string]any{"store": store, "error": errText}}
		if down {
			e.Title, e.Message = store+" is unavailable", errText
			if e.Message == "" {
				e.Message = "The removable datastore is not mounted"
			}
		}
		events = append(events, e)
	}
	// Certificates: expiring within three weeks.
	for _, cert := range list(pbsNode+"/certificates/info", nil) {
		after := num(cert["notafter"])
		if after == nil || *after == 0 || str(cert["filename"]) != "proxy.pem" {
			continue
		}
		days := int(math.Floor((*after - float64(unix)) / 86400))
		soon := days < 21
		step := "ok"
		switch {
		case days < 0:
			step = "expired"
		case days < 7:
			step = "week"
		case soon:
			step = "soon"
		}
		e := pbsEvent{Type: "certificateExpiring", ID: "cert:" + str(cert["fingerprint"]) + ":" + step, Key: "cert:proxy", Title: "PBS's certificate was renewed",
			Resolve: !soon, Data: map[string]any{"expires": iso(*after), "subject": str(cert["subject"]), "days": days}}
		switch {
		case days < 0:
			e.Title = "PBS's certificate has expired"
		case soon:
			e.Title = fmt.Sprintf("PBS's certificate expires in %d days", days)
		}
		events = append(events, e)
	}
	if len(events) > maxHealthEvents {
		events = events[:maxHealthEvents]
		complete = false
	}
	return events, unix - 60, complete
}

// taskPage is how many tasks one read asks for; maxHealthEvents bounds
// one poll's events (each is recorded once, so a later poll that reads
// them again adds nothing).
const (
	taskPage        = 500
	maxHealthEvents = 2000
)

func okOr(failed bool) string {
	if failed {
		return "failed"
	}
	return "ok"
}

// recordPBS records each event once (by its ID), raises or resolves its
// alert, starts the triggers listening for it and writes it to Activity.
func (m *Module) recordPBS(ctx context.Context, serverID, serverName, source string, events []pbsEvent) int {
	accepted := 0
	for _, e := range events {
		decl, ok := pbsEventTypes[e.Type]
		if !ok {
			continue
		}
		e.ID, e.Key, e.Title, e.Message = truncate(e.ID, 200), truncate(e.Key, 200), truncate(e.Title, 200), truncate(e.Message, 2000)
		data, _ := json.Marshal(e.Data)
		if len(data) > 64<<10 || len(e.Data) == 0 {
			data = []byte(`{}`)
		}
		id := platform.ID()
		tag, err := m.DB.Exec(ctx, `INSERT INTO proxmox_pbs_events(id,server_id,source,type,key,dedupe,title,message,resolve,data) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT (server_id,dedupe) WHERE dedupe<>'' DO NOTHING`, id, serverID, source, e.Type, e.Key, e.ID, e.Title, e.Message, e.Resolve, data)
		if err != nil || tag.RowsAffected() == 0 {
			continue
		}
		accepted++
		done := []string{}
		if decl[1] != "" && m.EventAlert != nil {
			key := pbsAlertKey(e.Type, serverID, e.Key)
			err := m.EventAlert(ctx, key, e.Type, decl[1], e.Title, e.Message, !e.Resolve)
			switch {
			case err != nil:
				done = append(done, "alert failed: "+err.Error())
			case e.Resolve:
				done = append(done, "alert resolved")
			default:
				done = append(done, decl[1]+" alert raised")
			}
		}
		if m.FireEvent != nil {
			n, err := m.FireEvent(ctx, PBSFired{Connection: serverID, ConnectionName: serverName, Source: source, Event: e.Type, Label: decl[0], ID: e.ID, Key: e.Key,
				Title: e.Title, Message: e.Message, Resolve: e.Resolve, Data: data, At: time.Now().UTC()})
			switch {
			case err != nil:
				done = append(done, "triggers failed: "+err.Error())
			case n == 1:
				done = append(done, "1 trigger started")
			case n > 1:
				done = append(done, fmt.Sprintf("%d triggers started", n))
			}
		}
		outcome := strings.Join(done, "; ")
		if outcome == "" {
			outcome = "recorded"
		}
		outcome = truncate(outcome, 300)
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_pbs_events SET outcome=$2 WHERE id=$1`, id, outcome)
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "proxmox", Action: "proxmox.pbs.event", Resource: serverID + "/" + e.Type, Outcome: outcome,
			Details: map[string]any{"source": source, "server": serverName, "key": e.Key, "id": e.ID, "title": e.Title}})
	}
	return accepted
}

// pluginStillInstalled says whether the retired plugin is installed: it
// keeps polling and receiving its own events until it is removed, so the
// built-in stays quiet meanwhile.
func (m *Module) pluginStillInstalled(ctx context.Context) bool {
	var yes bool
	_ = m.DB.QueryRow(ctx, `SELECT to_regclass('plugins') IS NOT NULL`).Scan(&yes)
	if !yes {
		return false
	}
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plugins WHERE id=$1)`, PBSPlugin).Scan(&yes)
	return yes
}

// PollPBS reads every backup server whose last poll is older than
// PBSPollEvery. Several Core replicas claim each interval once.
func (m *Module) PollPBS(ctx context.Context) {
	if m.pluginStillInstalled(ctx) {
		return
	}
	every := m.PBSPollEvery
	if every <= 0 {
		every = 5 * time.Minute
	}
	rows, err := m.DB.Query(ctx, `UPDATE proxmox_pbs_servers SET polled_at=now() WHERE polled_at IS NULL OR polled_at <= now()-make_interval(secs => $1)
 RETURNING id::text,name,poll_since`, every.Seconds())
	if err != nil {
		return
	}
	type due struct {
		id, name string
		since    int64
	}
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.id, &d.name, &d.since) == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		if ctx.Err() != nil {
			return
		}
		m.pollOne(ctx, d.id, d.name, d.since)
	}
}

func (m *Module) pollOne(ctx context.Context, id, name string, since int64) {
	pollCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	msg := ""
	c, err := m.pbsConnect(pollCtx, id)
	if err == nil {
		// The version answers first, so an unreachable server is one
		// error rather than an empty poll.
		if _, err = c.object(pollCtx, "/version", nil); err == nil {
			events, next, complete := pbsHealth(pollCtx, c, since, m.now())
			m.recordPBS(context.WithoutCancel(ctx), id, name, "health", events)
			// The cursor moves only past a complete read.
			if complete {
				_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_pbs_servers SET poll_since=$2 WHERE id::text=$1`, id, next)
			}
			m.cacheProtection(pollCtx, c)
		}
	}
	if err != nil {
		msg = truncate(err.Error(), 500)
		if ctx.Err() == nil {
			slog.WarnContext(ctx, "Proxmox Backup Server: health poll failed", "server", name, "error", msg)
		}
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_pbs_servers SET poll_error=$2 WHERE id::text=$1`, id, msg)
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM proxmox_pbs_events WHERE server_id::text=$1 AND at < now()-interval '30 days'`, id)
}

// pbsWebhook takes a server's notification. PBS sends the body the
// target's template makes: title, message, severity, timestamp and
// fields, with Authorization: Bearer <secret>.
func (m *Module) pbsWebhook(w http.ResponseWriter, r *http.Request) {
	m.pbsNotification(w, r, r.PathValue("id"))
}

// PBSWebhook answers the retired plugin's webhook address for its
// notifications source, so PBS servers sending there need no change.
func (m *Module) PBSWebhook(w http.ResponseWriter, r *http.Request, source, conn string) {
	if source != "notifications" {
		platform.Error(w, 404, "Not found")
		return
	}
	m.pbsNotification(w, r, conn)
}

// hookSlots caps how many notifications are taken at once; more wait for
// none and are answered 429, so PBS sends them again.
var hookSlots = make(chan struct{}, 16)

// bearer reads an Authorization header's bearer token: the word in any
// case, spaces around it trimmed.
func bearer(header string) (string, bool) {
	scheme, token, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}

func (m *Module) pbsNotification(w http.ResponseWriter, r *http.Request, id string) {
	select {
	case hookSlots <- struct{}{}:
		defer func() { <-hookSlots }()
	default:
		w.Header().Set("Retry-After", "5")
		platform.Error(w, 429, "Too many notifications at once; send it again shortly")
		return
	}
	notFound := func() { platform.Error(w, 404, "Not found") }
	if !uuidPattern.MatchString(id) {
		notFound()
		return
	}
	var name, sealed string
	if m.DB.QueryRow(r.Context(), `SELECT name,webhook_secret FROM proxmox_pbs_servers WHERE id::text=$1`, id).Scan(&name, &sealed) != nil || sealed == "" {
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
	got, ok := bearer(r.Header.Get("Authorization"))
	if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
		_, _ = m.DB.Exec(context.WithoutCancel(r.Context()), `UPDATE proxmox_pbs_servers SET webhook_rejected=webhook_rejected+1 WHERE id::text=$1`, id)
		platform.Error(w, 401, "The request is not signed with this webhook's secret")
		return
	}
	e, err := pbsNotificationEvent(body)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	n := m.recordPBS(context.WithoutCancel(r.Context()), id, name, "notifications", []pbsEvent{e})
	_, _ = m.DB.Exec(context.WithoutCancel(r.Context()), `UPDATE proxmox_pbs_servers SET webhook_at=now(),webhook_events=webhook_events+$2 WHERE id::text=$1`, id, n)
	platform.JSON(w, 200, map[string]int{"accepted": n})
}

// pbsNotificationEvent turns a notification into an event.
func pbsNotificationEvent(body []byte) (pbsEvent, error) {
	var b struct {
		Title     any            `json:"title"`
		Message   any            `json:"message"`
		Severity  any            `json:"severity"`
		Timestamp any            `json:"timestamp"`
		Fields    map[string]any `json:"fields"`
	}
	if json.Unmarshal(body, &b) != nil {
		return pbsEvent{}, fmt.Errorf("Send JSON, with the template on the backup server's Events tab")
	}
	severity := strings.ToLower(str(b.Severity))
	if severity == "" {
		severity = "info"
	}
	if b.Fields == nil {
		b.Fields = map[string]any{}
	}
	title := truncate(str(b.Title), 200)
	if title == "" {
		title = "PBS notification"
	}
	kind := str(b.Fields["type"])
	if kind == "" {
		kind = "notification"
	}
	subject := ""
	for _, k := range []string{"datastore", "job", "hostname"} {
		if s := str(b.Fields[k]); s != "" {
			subject = s
			break
		}
	}
	typ := "notification"
	if severity == "error" {
		typ = "notificationError"
	}
	var at any
	if n := num(b.Timestamp); n != nil && *n > 0 {
		at = iso(*n)
	}
	return pbsEvent{Type: typ, ID: "notify:" + digest(title, b.Message, b.Timestamp, b.Fields), Key: "notify:" + kind + ":" + subject, Title: title,
		Message: truncate(str(b.Message), 2000), Data: map[string]any{"severity": severity, "kind": kind, "subject": subject, "fields": b.Fields, "at": at}}, nil
}

// pbsWebhookSecret makes a new secret for a server's webhook and shows it
// once; it needs a recent sign-in.
func (m *Module) pbsWebhookSecret(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		platform.Error(w, 500, "Could not make a secret")
		return
	}
	secret := base64.RawURLEncoding.EncodeToString(raw)
	tag, err := m.DB.Exec(r.Context(), `UPDATE proxmox_pbs_servers SET webhook_secret=$2 WHERE id::text=$1`, r.PathValue("id"), m.Vault.Seal(secret))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Backup server not found")
		return
	}
	platform.Audit(m.DB, r, "proxmox.pbs.webhook_secret", r.PathValue("id"), "success")
	m.publish(r.Context())
	platform.JSON(w, 200, PBSWebhookSecret{Secret: secret, Path: "/hooks/proxmox-pbs/" + r.PathValue("id") + "/notifications",
		Body: `{"title": "{{ escape title }}", "message": "{{ escape message }}", "severity": "{{ severity }}", "timestamp": {{ timestamp }}, "fields": {{ json fields }}}`})
}

// PBSWebhookSecret is a webhook's new secret, shown once, with the path
// and the body template to give the backup server.
type PBSWebhookSecret struct {
	Secret string `json:"secret"`
	Path   string `json:"path"`
	Body   string `json:"body"`
}

// PBSEvent is a recorded event, newest first.
type PBSEvent struct {
	ID      string          `json:"id"`
	Source  string          `json:"source"`
	Type    string          `json:"type"`
	Label   string          `json:"label"`
	Key     string          `json:"key"`
	Title   string          `json:"title"`
	Message string          `json:"message"`
	Resolve bool            `json:"resolve"`
	Data    json.RawMessage `json:"data"`
	Outcome string          `json:"outcome"`
	At      time.Time       `json:"at"`
}

func (m *Module) pbsEvents(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,source,type,key,title,message,resolve,COALESCE(data,'{}'),outcome,at FROM proxmox_pbs_events
 WHERE server_id::text=$1 ORDER BY at DESC LIMIT 200`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load events")
		return
	}
	defer rows.Close()
	out := []PBSEvent{}
	for rows.Next() {
		var e PBSEvent
		if rows.Scan(&e.ID, &e.Source, &e.Type, &e.Key, &e.Title, &e.Message, &e.Resolve, &e.Data, &e.Outcome, &e.At) == nil {
			e.Label = pbsEventTypes[e.Type][0]
			out = append(out, e)
		}
	}
	platform.JSON(w, 200, out)
}
