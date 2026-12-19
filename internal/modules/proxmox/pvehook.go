package proxmox

// Proxmox VE notifications into WeManageIt: one action installs a webhook
// target and a matcher on the cluster that post to Core with a secret
// WeManageIt makes and keeps sealed. Core records each notification,
// raises alerts for warnings and errors through the normal alerter, and
// shows unknown types and rejected deliveries rather than dropping them.

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
)

const pveHookSchema = `CREATE TABLE IF NOT EXISTS proxmox_notification_events(id bigserial PRIMARY KEY,
 integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,received_at timestamptz NOT NULL DEFAULT now(),at timestamptz,
 severity text NOT NULL DEFAULT 'info',kind text NOT NULL DEFAULT '',subject text NOT NULL DEFAULT '',title text NOT NULL DEFAULT '',message text NOT NULL DEFAULT '',
 fields jsonb NOT NULL DEFAULT '{}',known boolean NOT NULL DEFAULT true);
CREATE INDEX IF NOT EXISTS proxmox_notification_events_at ON proxmox_notification_events(integration_id,received_at DESC);
ALTER TABLE proxmox_integrations ADD COLUMN IF NOT EXISTS webhook_kinds jsonb NOT NULL DEFAULT '[]';
ALTER TABLE proxmox_integrations ADD COLUMN IF NOT EXISTS webhook_installed_at timestamptz;
ALTER TABLE proxmox_integrations ADD COLUMN IF NOT EXISTS webhook_error text NOT NULL DEFAULT '';`

// pveHookName names the webhook target and the matcher on the cluster.
const pveHookName = "wemanageit"

// NotificationKinds are the notification types Proxmox VE sends that the
// matcher can pick.
var NotificationKinds = []string{"vzdump", "replication", "fencing", "package-updates", "system-mail"}

// notificationKeep is how many notifications are kept per cluster.
const notificationKeep = 500

// NotificationStatus is the webhook's state and its recent notifications.
type NotificationStatus struct {
	Installed   bool                `json:"installed"`
	InstalledAt *time.Time          `json:"installedAt"`
	Kinds       []string            `json:"kinds"`
	DeliveredAt *time.Time          `json:"deliveredAt"`
	Delivered   int64               `json:"delivered"`
	Rejected    int64               `json:"rejected"`
	Available   []string            `json:"available"`
	Recent      []NotificationEvent `json:"recent"`
	// Unknown counts notifications of a type WeManageIt does not know.
	Unknown int `json:"unknown"`
	// Error is why the last install failed, when it did.
	Error string `json:"error"`
}

// NotificationEvent is one notification Proxmox VE sent.
type NotificationEvent struct {
	ID         int64          `json:"id"`
	ReceivedAt time.Time      `json:"receivedAt"`
	At         *time.Time     `json:"at"`
	Severity   string         `json:"severity"`
	Kind       string         `json:"kind"`
	Subject    string         `json:"subject"`
	Title      string         `json:"title"`
	Message    string         `json:"message"`
	Fields     map[string]any `json:"fields"`
	Known      bool           `json:"known"`
}

// NotificationInput installs the webhook for the kinds chosen.
type NotificationInput struct {
	Kinds []string `json:"kinds"`
}

func (m *Module) registerNotifications(mux, public *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox/{id}/notifications", m.notificationStatus)
	mux.HandleFunc("POST /api/proxmox/{id}/notifications", m.installNotifications)
	mux.HandleFunc("DELETE /api/proxmox/{id}/notifications", m.removeNotifications)
	if public != nil {
		public.HandleFunc("POST /hooks/proxmox/{id}/notifications", m.pveNotification)
	}
}

func (m *Module) notificationStatus(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	s := NotificationStatus{Kinds: []string{}, Available: NotificationKinds, Recent: []NotificationEvent{}}
	var kinds []byte
	var sealed string
	if !uuidPattern.MatchString(cluster) || m.DB.QueryRow(ctx, `SELECT webhook_secret,webhook_installed_at,webhook_kinds,webhook_at,webhook_events,webhook_rejected,webhook_error
 FROM proxmox_integrations WHERE id::text=$1`, cluster).Scan(&sealed, &s.InstalledAt, &kinds, &s.DeliveredAt, &s.Delivered, &s.Rejected, &s.Error) != nil {
		platform.Error(w, 404, "Cluster not found")
		return
	}
	s.Installed = sealed != "" && s.InstalledAt != nil
	_ = json.Unmarshal(kinds, &s.Kinds)
	rows, err := m.DB.Query(ctx, `SELECT id,received_at,at,severity,kind,subject,title,message,fields,known FROM proxmox_notification_events
 WHERE integration_id::text=$1 ORDER BY received_at DESC,id DESC LIMIT 100`, cluster)
	if err == nil {
		for rows.Next() {
			var e NotificationEvent
			var fields []byte
			if rows.Scan(&e.ID, &e.ReceivedAt, &e.At, &e.Severity, &e.Kind, &e.Subject, &e.Title, &e.Message, &fields, &e.Known) == nil {
				_ = json.Unmarshal(fields, &e.Fields)
				if e.Fields == nil {
					e.Fields = map[string]any{}
				}
				if !e.Known {
					s.Unknown++
				}
				s.Recent = append(s.Recent, e)
			}
		}
		rows.Close()
	}
	platform.JSON(w, 200, s)
}

// notificationBody is the body template Proxmox fills for each notification.
const notificationBody = `{"title": "{{ escape title }}", "message": "{{ escape message }}", "severity": "{{ severity }}", "timestamp": {{ timestamp }}, "fields": {{ json fields }}}`

// hookForms are the webhook target's and the matcher's forms. The secret
// goes into Proxmox's secret store for the target and is referenced from
// the Authorization header, so it is not shown in the target's settings.
func hookForms(endpoint, secret string, kinds []string) (url.Values, url.Values) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	target := url.Values{"name": {pveHookName}, "url": {endpoint}, "method": {"post"}, "body": {b64(notificationBody)},
		"comment": {"Sends notifications to WeManageIt"}}
	target.Add("header", "name=Authorization,value="+b64("Bearer {{ secrets.token }}"))
	target.Add("header", "name=Content-Type,value="+b64("application/json"))
	target.Add("secret", "name=token,value="+b64(secret))
	matcher := url.Values{"name": {pveHookName}, "target": {pveHookName}, "mode": {"any"}, "comment": {"Notifications WeManageIt records"}}
	matcher.Add("match-field", "exact:type="+strings.Join(kinds, ","))
	return target, matcher
}

func (m *Module) installNotifications(w http.ResponseWriter, r *http.Request) {
	c, name, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in NotificationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	kinds := []string{}
	for _, k := range in.Kinds {
		if !slices.Contains(NotificationKinds, k) {
			platform.Error(w, 400, k+" is not a Proxmox notification type")
			return
		}
		if !slices.Contains(kinds, k) {
			kinds = append(kinds, k)
		}
	}
	if len(kinds) == 0 {
		platform.Error(w, 400, "Choose at least one notification type")
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	ps, err := m.provisionSettings(ctx)
	if err != nil || !strings.HasPrefix(ps.CoreURL, "https://") {
		platform.Error(w, 409, "Set Core's address under Provisioning settings first; Proxmox posts notifications there")
		return
	}
	if !m.guarded(w, r, "proxmox", "Install the notification webhook on "+name, "", "", true) {
		return
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		platform.Error(w, 500, "Could not make a secret")
		return
	}
	secret := base64.RawURLEncoding.EncodeToString(raw)
	endpoint := ps.CoreURL + "/hooks/proxmox/" + cluster + "/notifications"
	target, matcher := hookForms(endpoint, secret, kinds)
	// A target or matcher left from an earlier install is replaced.
	_ = c.Delete(ctx, "/cluster/notifications/matchers/"+pveHookName, nil)
	_ = c.Delete(ctx, "/cluster/notifications/endpoints/webhook/"+pveHookName, nil)
	err = c.Post(ctx, "/cluster/notifications/endpoints/webhook", target, nil)
	if err == nil {
		if err = c.Post(ctx, "/cluster/notifications/matchers", matcher, nil); err != nil {
			_ = c.Delete(ctx, "/cluster/notifications/endpoints/webhook/"+pveHookName, nil)
		}
	}
	if err == nil {
		kindsJSON, _ := json.Marshal(kinds)
		_, err = m.DB.Exec(ctx, `UPDATE proxmox_integrations SET webhook_secret=$2,webhook_kinds=$3,webhook_installed_at=now(),webhook_rejected=0,webhook_error='' WHERE id::text=$1`,
			cluster, m.Vault.SealFor("proxmox.webhook", cluster, secret), kindsJSON)
	}
	if err != nil {
		// The earlier target and matcher are gone: the webhook is recorded
		// as not installed, with why, rather than as still working.
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_integrations SET webhook_installed_at=NULL,webhook_error=$2 WHERE id::text=$1`, cluster, clean(err.Error(), 300))
	}
	m.answer(w, r, "proxmox.notifications.install", cluster, err, map[string]any{"kinds": kinds}, nil)
}

func (m *Module) removeNotifications(w http.ResponseWriter, r *http.Request) {
	c, name, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if !m.guarded(w, r, "proxmox", "Remove the notification webhook from "+name, name, in.Confirm, true) {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	var errs []string
	for _, p := range []string{"/cluster/notifications/matchers/" + pveHookName, "/cluster/notifications/endpoints/webhook/" + pveHookName} {
		if err := c.Delete(ctx, p, nil); err != nil && !strings.Contains(err.Error(), "404") && !strings.Contains(strings.ToLower(err.Error()), "not exist") {
			errs = append(errs, err.Error())
		}
	}
	var err error
	if len(errs) > 0 {
		err = errors.New(strings.Join(errs, "; "))
	} else {
		// Without the secret, the hook answers as if it did not exist.
		_, err = m.DB.Exec(ctx, `UPDATE proxmox_integrations SET webhook_secret='',webhook_installed_at=NULL,webhook_kinds='[]' WHERE id::text=$1`, cluster)
	}
	m.answer(w, r, "proxmox.notifications.remove", cluster, err, nil, nil)
}

// pveNotification takes one notification from the cluster's webhook.
func (m *Module) pveNotification(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	notFound := func() { platform.Error(w, 404, "Not found") }
	if !uuidPattern.MatchString(id) {
		notFound()
		return
	}
	ctx := context.WithoutCancel(r.Context())
	var name, sealed string
	if m.DB.QueryRow(ctx, `SELECT name,webhook_secret FROM proxmox_integrations WHERE id::text=$1`, id).Scan(&name, &sealed) != nil || sealed == "" {
		notFound()
		return
	}
	// Slots are taken only for a hook that exists: this webhook's own pool,
	// and at most pveHookPerID at once per cluster.
	release, ok := pveHookSlots.take(id)
	if !ok {
		w.Header().Set("Retry-After", "5")
		platform.Error(w, 429, "Too many notifications at once; send it again shortly")
		return
	}
	defer release()
	secret, legacy, err := m.Vault.OpenFor("proxmox.webhook", id, sealed)
	if err != nil {
		platform.Error(w, 500, "The webhook's secret could not be read")
		return
	}
	if legacy {
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_integrations SET webhook_secret=$2 WHERE id::text=$1 AND webhook_secret=$3`, id, m.Vault.SealFor("proxmox.webhook", id, secret), sealed)
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		platform.Error(w, 413, "Notification bodies are up to 1 MiB")
		return
	}
	got, ok := bearer(r.Header.Get("Authorization"))
	if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_integrations SET webhook_rejected=webhook_rejected+1 WHERE id::text=$1`, id)
		platform.Error(w, 401, "The request is not signed with this webhook's secret")
		return
	}
	e, err := parseNotification(body)
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_integrations SET webhook_rejected=webhook_rejected+1 WHERE id::text=$1`, id)
		platform.Error(w, 400, err.Error())
		return
	}
	fields, _ := json.Marshal(e.Fields)
	if _, err = m.DB.Exec(ctx, `INSERT INTO proxmox_notification_events(integration_id,at,severity,kind,subject,title,message,fields,known) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		id, e.At, e.Severity, e.Kind, e.Subject, e.Title, e.Message, fields, e.Known); err != nil {
		platform.Error(w, 500, "The notification could not be recorded")
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_integrations SET webhook_at=now(),webhook_events=webhook_events+1 WHERE id::text=$1`, id)
	_, _ = m.DB.Exec(ctx, `DELETE FROM proxmox_notification_events WHERE integration_id=$1 AND id < (SELECT id FROM proxmox_notification_events
 WHERE integration_id=$1 ORDER BY id DESC OFFSET $2 LIMIT 1)`, id, notificationKeep-1)
	m.notificationAlert(ctx, id, name, e)
	platform.JSON(w, 200, map[string]int{"accepted": 1})
}

// parseNotification reads a notification as hostile input: sizes are
// capped, the severity is one Proxmox knows, and an unknown type is kept
// and marked rather than dropped.
func parseNotification(body []byte) (NotificationEvent, error) {
	var b struct {
		Title     any            `json:"title"`
		Message   any            `json:"message"`
		Severity  any            `json:"severity"`
		Timestamp any            `json:"timestamp"`
		Fields    map[string]any `json:"fields"`
	}
	if json.Unmarshal(body, &b) != nil {
		return NotificationEvent{}, errors.New("Send JSON with the body WeManageIt set on the webhook target")
	}
	e := NotificationEvent{Severity: strings.ToLower(clean(str(b.Severity), 20)), Title: clean(str(b.Title), 200), Message: truncate(str(b.Message), 4000), Fields: map[string]any{}}
	if !slices.Contains([]string{"info", "notice", "warning", "error", "unknown"}, e.Severity) {
		e.Severity = "unknown"
	}
	if e.Title == "" {
		e.Title = "Proxmox notification"
	}
	// Only short string fields are kept.
	for k, v := range b.Fields {
		if len(e.Fields) >= 30 || len(k) > 64 {
			break
		}
		if s, ok := v.(string); ok {
			e.Fields[clean(k, 64)] = clean(s, 200)
		}
	}
	e.Kind, _ = e.Fields["type"].(string)
	e.Known = slices.Contains(NotificationKinds, e.Kind)
	if e.Kind == "" {
		e.Kind = "unknown"
	}
	for _, k := range []string{"job-id", "hostname"} {
		if s, _ := e.Fields[k].(string); s != "" {
			e.Subject = s
			break
		}
	}
	if n := num(b.Timestamp); n != nil && *n > 0 && *n < 1e11 {
		t := time.Unix(int64(*n), 0).UTC()
		e.At = &t
	}
	return e, nil
}

// hookPool limits the Proxmox VE webhook: pveHookTotal at once in all, and
// pveHookPerID per cluster.
type hookPool struct {
	mu    sync.Mutex
	total int
	per   map[string]int
}

const (
	pveHookTotal = 16
	pveHookPerID = 4
)

var pveHookSlots = &hookPool{per: map[string]int{}}

func (p *hookPool) take(id string) (func(), bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.total >= pveHookTotal || p.per[id] >= pveHookPerID {
		return nil, false
	}
	p.total++
	p.per[id]++
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.total--
		if p.per[id]--; p.per[id] <= 0 {
			delete(p.per, id)
		}
	}, true
}

// notificationWindow is how far a notification's own time may be from
// now and still change alerts.
const notificationWindow = 24 * time.Hour

// notificationAlert raises an alert for a warning or an error, and
// resolves it when the same kind and subject report success. A
// notification dated outside the window changes no alert, and a success
// older than the newest warning or error for the same kind and subject
// does not resolve it.
func (m *Module) notificationAlert(ctx context.Context, cluster, name string, e NotificationEvent) {
	key := "proxmox:" + cluster + ":notify:" + e.Kind + ":" + e.Subject
	now := m.now()
	at := now
	if e.At != nil {
		at = *e.At
	}
	if at.Before(now.Add(-notificationWindow)) || at.After(now.Add(10*time.Minute)) {
		return
	}
	if e.Severity == "info" || e.Severity == "notice" {
		var newer bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_notification_events WHERE integration_id::text=$1 AND kind=$2 AND subject=$3
 AND severity IN ('warning','error') AND COALESCE(at,received_at)>$4)`, cluster, e.Kind, e.Subject, at).Scan(&newer)
		if newer {
			return
		}
	}
	switch e.Severity {
	case "error":
		m.alert(ctx, key, cluster, name, "critical", clean(name+": "+e.Title, 200), clean(e.Message, 1000), true)
	case "warning":
		m.alert(ctx, key, cluster, name, "warning", clean(name+": "+e.Title, 200), clean(e.Message, 1000), true)
	case "info", "notice":
		m.alert(ctx, key, cluster, name, "info", "", "Proxmox reported "+e.Kind+" succeeded", false)
	}
}
