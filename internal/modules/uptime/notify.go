package uptime

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/probe"
)

// Alert is a notification the module asks the alerts module to deliver.
type Alert struct {
	Key   string
	Type  string
	Level string
	Title string
	// Message is the alert's text; Details are named facts.
	Message   string
	MonitorID string
	Monitor   string
	Details   map[string]string
	// Route names the Alerters that deliver it; Tags are the monitor's
	// tag IDs for allow and block lists.
	Route []string
	Tags  []string
}

// Alert types, as the alerts module names them.
const (
	AlertMonitor     = "uptime_monitor"
	AlertCertificate = "uptime_certificate"
	// AlertPath warns that Core cannot reach a service agents confirm is
	// up; AlertCore that Core's own network is degraded.
	AlertPath = "uptime_path"
	AlertCore = "uptime_core"
)

// Notifier delivers alerts; the server wires it to the alerts module.
type Notifier struct {
	Raise   func(ctx context.Context, a Alert) error
	Resolve func(ctx context.Context, key, message string) error
	Notify  func(ctx context.Context, a Alert) error
}

func monitorKey(id string) string { return "uptime:" + id }
func certKey(id string) string    { return "uptime-cert:" + id }
func domainKey(id string) string  { return "uptime-domain:" + id }

// route reads who a monitor notifies: its Alerters and tags, and what it
// checks.
func (m *Module) route(ctx context.Context, id string) (alerters, tags []string, target string) {
	if m.DB == nil {
		return nil, nil, ""
	}
	var spec map[string]any
	var resource *Resource
	_ = m.DB.QueryRow(ctx, `SELECT alerters::text[],ARRAY(SELECT tag_id::text FROM uptime_monitor_tags WHERE monitor_id=m.id),spec,resource
 FROM uptime_monitors m WHERE id::text=$1`, id).Scan(&alerters, &tags, &spec, &resource)
	switch {
	case resource != nil:
		target = resource.Label
		if target == "" {
			target = resource.Name
		}
	case spec["url"] != nil:
		target, _ = spec["url"].(string)
	case spec["hostname"] != nil:
		target, _ = spec["hostname"].(string)
		if p, ok := spec["port"].(float64); ok && p > 0 {
			target += ":" + strconv.Itoa(int(p))
		}
	}
	return alerters, tags, target
}

// notify turns a change of state into an alert: down opens it, up resolves
// it, and reminders while down are one-time events. Pending, maintenance
// and paused states notify nobody, as in Uptime Kuma.
func (m *Module) notify(ctx context.Context, c Change) {
	if c.Tenant > tenant.Platform {
		m.tellTenant(ctx, c)
		return
	}
	n := m.Notifier
	if n.Raise == nil {
		return
	}
	alerters, tags, target := m.route(ctx, c.MonitorID)
	details := map[string]string{"Monitor": c.Name}
	if target != "" {
		details["Checks"] = target
	}
	if c.Message != "" {
		details["Result"] = c.Message
	}
	if c.Latency != nil {
		details["Response time"] = strconv.Itoa(*c.Latency) + " ms"
	}
	a := Alert{Key: monitorKey(c.MonitorID), Type: AlertMonitor, Level: "critical", MonitorID: c.MonitorID, Monitor: c.Name,
		Message: c.Message, Details: details, Route: alerters, Tags: tags}
	var err error
	switch {
	case c.Resend && c.To == Down:
		a.Key = fmt.Sprintf("uptime-reminder:%s:%d", c.MonitorID, c.At.UnixNano())
		a.Title = c.Name + " is still down"
		err = n.Notify(ctx, a)
	case c.To == Down:
		a.Title = c.Name + " is down"
		err = n.Raise(ctx, a)
	case c.To == Up && c.From == Down:
		msg := "Up again"
		if c.Message != "" {
			msg += ": " + c.Message
		}
		err = n.Resolve(ctx, a.Key, msg)
	}
	if err != nil {
		slog.ErrorContext(ctx, "Uptime: notifying about a monitor failed", "monitor_id", c.MonitorID, "error", err)
	}
}

// expiry warns as a certificate or domain registration nears its end:
// the first warning day crossed opens an alert (critical at the shortest
// warning or once expired), each later one sends a reminder, and a renewal
// resolves it. notified is the warning day last sent (0 for none); expiry
// returns the new one.
func (m *Module) expiry(ctx context.Context, key, what, monitorID, name string, notAfter time.Time, days []int, notified int) int {
	n := m.Notifier
	if n.Raise == nil || len(days) == 0 {
		return notified
	}
	left := int(math.Floor(time.Until(notAfter).Hours() / 24))
	if left > slices.Max(days) {
		if notified != 0 {
			if err := n.Resolve(ctx, key, what+" renewed: valid until "+notAfter.UTC().Format("2006-01-02")); err != nil {
				slog.ErrorContext(ctx, "Uptime: resolving an expiry alert failed", "alert_key", key, "error", err)
			}
		}
		return 0
	}
	// The warning day crossed: the smallest of the days not below what is
	// left.
	crossed := 0
	for _, d := range days {
		if d >= left && (crossed == 0 || d < crossed) {
			crossed = d
		}
	}
	if left < 0 {
		crossed = -1
	}
	if notified != 0 && (crossed >= notified || (notified == -1)) {
		return notified
	}
	alerters, tags, target := m.route(ctx, monitorID)
	level := "warning"
	if crossed == slices.Min(days) || left < 0 {
		level = "critical"
	}
	title := fmt.Sprintf("%s for %s expires in %d days", what, name, left)
	if left < 0 {
		title = fmt.Sprintf("%s for %s has expired", what, name)
	}
	a := Alert{Key: key, Type: AlertCertificate, Level: level, Title: title, MonitorID: monitorID, Monitor: name, Route: alerters, Tags: tags,
		Message: title, Details: map[string]string{"Monitor": name, "Checks": target, "Expires": notAfter.UTC().Format(time.RFC1123)}}
	var err error
	if notified == 0 {
		err = n.Raise(ctx, a)
	} else {
		// The alert is open; later warning days are reminders.
		a.Key = fmt.Sprintf("%s:%d", key, crossed)
		err = n.Notify(ctx, a)
	}
	if err != nil {
		slog.ErrorContext(ctx, "Uptime: sending an expiry alert failed", "alert_key", key, "error", err)
		return notified
	}
	return crossed
}

// checkCert follows a monitor's certificate after each check.
func (s *scheduler) checkCert(ctx context.Context, id string, cert *probe.Cert) {
	if cert == nil || cert.ChainNotAfter.IsZero() {
		return
	}
	s.mu.Lock()
	l := s.mons[id]
	if l == nil || !l.certExpiry || l.tenant > tenant.Platform {
		s.mu.Unlock()
		return
	}
	days, notified, name := s.certDays, l.certNotified, l.name
	s.mu.Unlock()
	next := s.m.expiry(ctx, certKey(id), "The certificate", id, name, cert.ChainNotAfter, days, notified)
	if next == notified {
		return
	}
	s.mu.Lock()
	if l := s.mons[id]; l != nil {
		l.certNotified = next
	}
	s.mu.Unlock()
	if _, err := s.m.DB.Exec(ctx, `UPDATE uptime_state SET cert_notified=$2 WHERE monitor_id::text=$1`, id, next); err != nil {
		slog.ErrorContext(ctx, "Uptime: saving the certificate notification state failed", "monitor_id", id, "error", err)
	}
}

// applyAlerters adds an Alerter to every monitor (Uptime Kuma's "apply on
// all existing monitors").
func (m *Module) applyAlerter(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Alerter not found")
		return
	}
	var exists bool
	if err := m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM alerters WHERE id::text=$1)`, id).Scan(&exists); err != nil || !exists {
		platform.Error(w, 404, "Alerter not found")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE uptime_monitors SET alerters=array_append(alerters,$1::uuid),version=version+1,updated_at=now() WHERE NOT $1::uuid=ANY(alerters)`, id)
	if err != nil {
		platform.Error(w, 500, "Could not add the Alerter to the monitors")
		return
	}
	platform.Audit(m.DB, r, "uptime.alerter.apply", "alerter:"+id, "success")
	platform.JSON(w, 200, map[string]int64{"monitors": tag.RowsAffected()})
}
