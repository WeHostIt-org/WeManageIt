package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestUptimeNotifications covers monitor alerts: a monitor's chosen
// Alerters receive its down and up, others do not; monitors without a
// choice go by rules; defaults tick Alerters on new monitors; apply-to-all;
// and the Prometheus metrics.
func TestUptimeNotifications(t *testing.T) {
	f := newInfraFixture(t, "uptimenotify", nil)
	var healthy atomic.Bool
	healthy.Store(true)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() {
			http.Error(w, "broken", 503)
			return
		}
		io.WriteString(w, "ok")
	}))
	defer target.Close()
	hook := func(name string, extra map[string]any) string {
		var a struct{ ID string }
		body := map[string]any{"name": name, "kind": "webhook", "enabled": true, "minLevel": "info", "sendResolved": true,
			"destination": map[string]any{"url": "https://hooks.example.org/" + name}}
		for k, v := range extra {
			body[k] = v
		}
		f.decode(f.call(f.admin, "POST", "/api/alerters", body, 200), &a)
		return a.ID
	}
	chosen := hook("chosen", nil)
	ruled := hook("by-rules", map[string]any{"types": []string{"uptime_monitor"}})
	other := hook("backups-only", map[string]any{"types": []string{"backup_run"}})
	def := hook("default", map[string]any{"uptimeDefault": true, "types": []string{"backup_run"}})

	deliveries := func(alerter string) []string {
		t.Helper()
		rows, err := f.app.Uptime.DB.Query(f.ctx, `SELECT d.event||':'||a.type FROM alert_deliveries d JOIN alerts a ON a.id=d.alert_id WHERE d.alerter_id=$1 ORDER BY d.id`, alerter)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := []string{}
		for rows.Next() {
			var s string
			rows.Scan(&s)
			out = append(out, s)
		}
		return out
	}
	var mon struct {
		ID       string
		Alerters []string
	}
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "Shop", "type": "http", "spec": map[string]any{"url": target.URL},
		"alerters": []string{chosen}}, 200), &mon)
	if len(mon.Alerters) != 1 {
		t.Fatalf("an explicit choice replaces the defaults: %+v", mon.Alerters)
	}
	check := func(id string) {
		t.Helper()
		if err := f.app.Uptime.CheckOnce(f.ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	check(mon.ID)
	healthy.Store(false)
	check(mon.ID)
	healthy.Store(true)
	check(mon.ID)
	if got := strings.Join(deliveries(chosen), ","); got != "open:uptime_monitor,resolve:uptime_monitor" {
		t.Fatalf("chosen Alerter got %q", got)
	}
	if got := deliveries(ruled); len(got) != 0 {
		t.Fatalf("a routed alert reached an Alerter by its rules: %v", got)
	}
	// Without a choice, new monitors get the default Alerters; rules
	// select the alert for the rest.
	var plain struct {
		ID       string
		Alerters []string
	}
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "Blog", "type": "http", "spec": map[string]any{"url": target.URL}}, 200), &plain)
	if len(plain.Alerters) != 1 || plain.Alerters[0] != def {
		t.Fatalf("defaults %v, want %s", plain.Alerters, def)
	}
	f.call(f.admin, "PUT", "/api/uptime/monitors/"+plain.ID, map[string]any{"name": "Blog", "type": "http", "spec": map[string]any{"url": target.URL}, "alerters": []string{}, "version": 1}, 200)
	healthy.Store(false)
	check(plain.ID)
	healthy.Store(true)
	if got := strings.Join(deliveries(ruled), ","); got != "open:uptime_monitor" {
		t.Fatalf("Alerter by rules got %q", got)
	}
	if got := deliveries(other); len(got) != 0 {
		t.Fatalf("an Alerter for other types got %v", got)
	}
	// Apply to every monitor.
	var applied struct{ Monitors int }
	f.decode(f.call(f.admin, "POST", "/api/uptime/alerters/"+other+"/apply", nil, 200), &applied)
	if applied.Monitors != 2 {
		t.Fatalf("applied to %d monitors", applied.Monitors)
	}
	viewer := f.user("notify-viewer", "viewer")
	f.call(viewer, "POST", "/api/uptime/alerters/"+other+"/apply", nil, 403)
	// Prometheus metrics with Kuma's names.
	metrics := string(f.call(viewer, "GET", "/api/uptime/metrics", nil, 200))
	if !strings.Contains(metrics, `monitor_status{monitor_id="`+mon.ID+`",monitor_name="Shop",monitor_type="http"`) || !strings.Contains(metrics, "monitor_response_time{") {
		t.Fatalf("metrics:\n%s", metrics)
	}
	// Registered kinds are listed for the form.
	kinds := string(f.call(f.admin, "GET", "/api/alerters/kinds", nil, 200))
	for _, k := range []string{`"name":"webhook"`, `"name":"pagerduty"`, `"name":"teams"`} {
		if !strings.Contains(kinds, k) {
			t.Fatalf("kinds lack %s", k)
		}
	}
	// A chat Channel goes without technical details until someone chooses,
	// and an update that does not say keeps the choice.
	var chat struct {
		ID               string
		TechnicalDetails bool
		Version          int
	}
	body := map[string]any{"name": "public chat", "kind": "discord", "enabled": true, "minLevel": "info", "destination": map[string]any{"url": "https://hooks.example.org/chat"}}
	put := func(v any) {
		t.Helper()
		body["version"], body["technicalDetails"] = chat.Version, v
		f.decode(f.call(f.admin, "PUT", "/api/alerters/"+chat.ID, body, 200), &chat)
	}
	f.decode(f.call(f.admin, "POST", "/api/alerters", body, 200), &chat)
	if chat.TechnicalDetails {
		t.Fatal("a new chat Channel carries technical details")
	}
	put(true)
	if !chat.TechnicalDetails {
		t.Fatal("the choice was not saved")
	}
	if put(nil); !chat.TechnicalDetails {
		t.Fatal("the choice was not kept")
	}
}
