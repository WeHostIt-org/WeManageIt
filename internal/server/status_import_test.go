package server

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"wemanageit/internal/kuma/kumafake"
)

type kumaImport struct {
	ID          string `json:"id"`
	Source      string `json:"source"`
	KumaVersion string `json:"kumaVersion"`
	Version     int    `json:"version"`
	Items       []struct {
		Key, Kind, Name, Status, Action string
		Actions                         []string
		Reasons, Notes                  []string
		ExistingID                      string
		Result                          *struct{ Status, Message, ID string }
	} `json:"items"`
	DockerHosts []struct {
		ID, Name, EnvironmentID string
	} `json:"dockerHosts"`
	HistoryBeats int      `json:"historyBeats"`
	Notes        []string `json:"notes"`
}

func (k kumaImport) item(t *testing.T, key string) int {
	t.Helper()
	for i, it := range k.Items {
		if it.Key == key {
			return i
		}
	}
	t.Fatalf("no item %s", key)
	return -1
}

// TestStatusKumaImport covers importing from Uptime Kuma: a 1.x backup and
// a live 2.x over Socket.IO, the plan and its statuses, Docker host
// mapping, applying with a result per item, kept push tokens, history,
// re-running (everything skips), updating, admin-only access, and the
// Kuma-shaped export read back as a plan where everything already exists.
func TestStatusKumaImport(t *testing.T) {
	f := newInfraFixture(t, "kumaimport", newFakeEngine())
	operator := f.user("ki-operator", "operator")
	backup, err := os.ReadFile("../kuma/testdata/kuma1-backup.json")
	if err != nil {
		t.Fatal(err)
	}

	// Only administrators import and export.
	f.call(operator, "POST", "/api/uptime/imports", map[string]string{"source": "backup", "file": string(backup)}, 403)
	f.call(operator, "GET", "/api/uptime/imports", nil, 403)
	f.call(operator, "GET", "/api/uptime/export", nil, 403)
	f.call(f.admin, "POST", "/api/uptime/imports", map[string]string{"source": "backup", "file": "{}"}, 400)

	// A 1.x backup.
	raw := f.call(f.admin, "POST", "/api/uptime/imports", map[string]string{"source": "backup", "file": string(backup)}, 200)
	for _, secret := range []string{"probe-pass", "mail-pass", "proxy-pass", "hooks.slack.com", "AbCdEf1234GhIjKl5678"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("the plan shows %s", secret)
		}
	}
	var plan kumaImport
	f.decode(raw, &plan)
	f.call(operator, "GET", "/api/uptime/imports/"+plan.ID, nil, 403)
	counts := map[string]int{}
	attention := map[string]bool{}
	for _, it := range plan.Items {
		counts[it.Kind]++
		if it.Status == "attention" {
			attention[it.Name] = true
			if it.Action != "skip" || len(it.Reasons) == 0 {
				t.Errorf("%s: %s %v", it.Name, it.Action, it.Reasons)
			}
		} else if it.Status != "new" || it.Action != "create" {
			t.Errorf("%s: %s %s", it.Name, it.Status, it.Action)
		}
	}
	if plan.Source != "backup" || plan.KumaVersion != "1.23.16" || counts["tag"] != 2 || counts["proxy"] != 0 || counts["notification"] != 20 || counts["monitor"] != 27 {
		t.Fatalf("plan %s %s %v", plan.Source, plan.KumaVersion, counts)
	}
	for _, name := range []string{"Apprise", "Nostr", "Carrier pigeon", "Postgres container"} {
		if !attention[name] {
			t.Errorf("%s does not need attention", name)
		}
	}
	if len(attention) != 4 {
		t.Errorf("attention %v", attention)
	}
	if len(plan.DockerHosts) != 1 || plan.DockerHosts[0].EnvironmentID != "" {
		t.Fatalf("docker hosts %+v", plan.DockerHosts)
	}

	// Map the Docker host and give an Apprise API: both become new.
	f.call(f.admin, "PUT", "/api/uptime/imports/"+plan.ID+"/mapping", map[string]any{"dockerHosts": map[string]string{"1": f.env}, "version": plan.Version + 5}, 409)
	f.call(f.admin, "PUT", "/api/uptime/imports/"+plan.ID+"/mapping", map[string]any{"dockerHosts": map[string]string{"9": f.env}, "version": plan.Version}, 400)
	f.decode(f.call(f.admin, "PUT", "/api/uptime/imports/"+plan.ID+"/mapping", map[string]any{"dockerHosts": map[string]string{"1": f.env},
		"appriseUrl": "http://apprise.internal:8000/notify", "version": plan.Version}, 200), &plan)
	for _, key := range []string{"monitor:10", "notification:11"} {
		if it := plan.Items[plan.item(t, key)]; it.Status != "new" {
			t.Fatalf("%s: %s %v", key, it.Status, it.Reasons)
		}
	}

	// Apply.
	f.call(f.admin, "POST", "/api/uptime/imports/"+plan.ID+"/apply", map[string]any{"version": plan.Version - 1}, 409)
	state, out := f.wait(f.call(f.admin, "POST", "/api/uptime/imports/"+plan.ID+"/apply", map[string]any{"version": plan.Version,
		"actions": map[string]string{"monitor:7": "skip"}}, 202))
	if state != "succeeded" {
		t.Fatalf("apply %s: %s", state, out)
	}
	for _, want := range []string{"✓ Created monitor Website", "✓ Created notification Discord ops", "✓ Created tag Production", "– Skipped monitor Gateway: not chosen",
		"! Needs attention: notification Nostr", "Created 46, updated 0, skipped 1, needs attention 2, failed 0."} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	var monitors []uptimeMonitor
	f.decode(f.call(f.admin, "GET", "/api/uptime/monitors", nil, 200), &monitors)
	byName := map[string]uptimeMonitor{}
	for _, m := range monitors {
		byName[m.Name] = m
	}
	if len(monitors) != 26 {
		t.Fatalf("%d monitors", len(monitors))
	}
	var site struct {
		ParentID *string  `json:"parentId"`
		ProxyID  *string  `json:"proxyId"`
		Alerters []string `json:"alerters"`
		Secrets  []string `json:"secrets"`
		Tags     []struct{ Name, Value string }
		Spec     map[string]any `json:"spec"`
	}
	f.decode(f.call(f.admin, "GET", "/api/uptime/monitors/"+byName["Website"].ID, nil, 200), &site)
	// Kuma's backup has no proxies, so Website connects directly.
	if site.ParentID == nil || *site.ParentID != byName["Production"].ID || site.ProxyID != nil || len(site.Alerters) != 2 || len(site.Tags) != 1 ||
		site.Tags[0].Name != "Production" || site.Tags[0].Value != "eu" || !strings.Contains(strings.Join(site.Secrets, ","), "auth.password") {
		t.Fatalf("website %+v", site)
	}
	var docker struct {
		Resource struct{ EnvironmentID, Name string } `json:"resource"`
	}
	f.decode(f.call(f.admin, "GET", "/api/uptime/monitors/"+byName["Postgres container"].ID, nil, 200), &docker)
	if docker.Resource.EnvironmentID != f.env || docker.Resource.Name != "postgres" {
		t.Fatalf("docker %+v", docker)
	}
	// Kuma's push token keeps working.
	res, err := http.Get(f.srv.URL + "/api/push/AbCdEf1234GhIjKl5678?status=up&msg=OK")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("push with Kuma's token: %d %s", res.StatusCode, body)
	}
	var alerterList []struct{ Name, Kind string }
	f.decode(f.call(f.admin, "GET", "/api/alerters", nil, 200), &alerterList)
	if len(alerterList) != 18 {
		t.Fatalf("%d Alerters", len(alerterList))
	}
	// Results are kept with the plan.
	f.decode(f.call(f.admin, "GET", "/api/uptime/imports/"+plan.ID, nil, 200), &plan)
	if r := plan.Items[plan.item(t, "monitor:2")].Result; r == nil || r.Status != "created" || r.ID != byName["Website"].ID {
		t.Fatalf("result %+v", r)
	}
	if r := plan.Items[plan.item(t, "notification:12")].Result; r == nil || r.Status != "attention" || r.Message == "" {
		t.Fatalf("attention result %+v", r)
	}

	// Applying again skips what exists; updating replaces settings.
	for _, it := range plan.Items {
		if it.Status == "new" && it.Key != "monitor:7" {
			t.Errorf("%s is still new", it.Key)
		}
		if it.Status == "exists" && it.Action != "skip" {
			t.Errorf("%s would be %s", it.Key, it.Action)
		}
	}
	ssh := byName["SSH"]
	f.call(f.admin, "PUT", "/api/uptime/monitors/"+ssh.ID, map[string]any{"name": "SSH", "type": "port", "intervalSeconds": 300, "version": ssh.Version,
		"spec": map[string]any{"hostname": "bastion.example.org", "port": 22}}, 200)
	state, out = f.wait(f.call(f.admin, "POST", "/api/uptime/imports/"+plan.ID+"/apply", map[string]any{"version": plan.Version,
		"actions": map[string]string{"monitor:6": "update", "monitor:7": "skip"}}, 202))
	if state != "succeeded" || !strings.Contains(out, "↻ Updated monitor SSH") || !strings.Contains(out, "Created 0, updated 1,") {
		t.Fatalf("re-run %s:\n%s", state, out)
	}
	var sshAfter struct{ IntervalSeconds int }
	f.decode(f.call(f.admin, "GET", "/api/uptime/monitors/"+ssh.ID, nil, 200), &sshAfter)
	if sshAfter.IntervalSeconds != 120 {
		t.Fatalf("update kept interval %d", sshAfter.IntervalSeconds)
	}
	f.decode(f.call(f.admin, "GET", "/api/uptime/monitors", nil, 200), &monitors)
	if len(monitors) != 26 {
		t.Fatalf("re-run made %d monitors", len(monitors))
	}

	// A live Kuma 2.x with 2FA and history.
	fixture, _ := os.ReadFile("../kuma/testdata/kuma2-live.json")
	kumaSrv := kumafake.New(fixture)
	defer kumaSrv.Close()
	kumaSrv.Token = "424242"
	kumaSrv.RecentBeats = true
	source := map[string]any{"source": "live", "address": kumaSrv.URL, "username": "admin", "password": "secret", "historyDays": 30}
	if b := f.call(f.admin, "POST", "/api/uptime/imports", source, 400); !strings.Contains(string(b), "2FA") {
		t.Fatalf("2FA: %s", b)
	}
	source["token"] = "424242"
	var live kumaImport
	f.decode(f.call(f.admin, "POST", "/api/uptime/imports", source, 200), &live)
	if live.Source != "live" || live.KumaVersion != "2.0.2" || live.HistoryBeats != 4 || len(live.DockerHosts) != 1 || live.DockerHosts[0].EnvironmentID != f.env {
		t.Fatalf("live %+v", live)
	}
	if it := live.Items[live.item(t, "monitor:1")]; it.Status != "exists" {
		t.Fatalf("Website from Kuma 2: %s", it.Status)
	}
	for _, key := range []string{"page:public", "incident:public", "domain:status.example.org", "maintenance:1", "maintenance:2", "tag:unused", "monitor:8", "proxy:1"} {
		if it := live.Items[live.item(t, key)]; it.Status != "new" {
			t.Errorf("%s: %s %v", key, it.Status, it.Reasons)
		}
	}
	if !strings.Contains(strings.Join(live.Notes, " "), "API key") {
		t.Errorf("notes %v", live.Notes)
	}
	state, out = f.wait(f.call(f.admin, "POST", "/api/uptime/imports/"+live.ID+"/apply", map[string]any{"version": live.Version, "history": true, "paused": true}, 202))
	if state != "succeeded" || !strings.Contains(out, "✓ Created page Public status") || !strings.Contains(out, "✓ Created domain status.example.org") {
		t.Fatalf("live apply %s:\n%s", state, out)
	}
	var heartbeat struct {
		ID     string
		Active bool
	}
	var beats, kept int
	f.decode(f.call(f.admin, "GET", "/api/uptime/monitors", nil, 200), &monitors)
	for _, m := range monitors {
		if m.Name == "Heartbeat" {
			heartbeat.ID, heartbeat.Active = m.ID, m.Active
		}
		byName[m.Name] = m
	}
	if heartbeat.ID == "" || heartbeat.Active {
		t.Fatalf("heartbeat %+v", heartbeat)
	}
	if err := f.app.Uptime.DB.QueryRow(f.ctx, `SELECT count(*) FROM uptime_beats WHERE monitor_id=$1 AND vantage='kuma'`, heartbeat.ID).Scan(&beats); err != nil || beats != 1 {
		t.Fatalf("history beats %d %v", beats, err)
	}
	if err := f.app.Uptime.DB.QueryRow(f.ctx, `SELECT count(*) FROM uptime_stats WHERE monitor_id=$1`, heartbeat.ID).Scan(&kept); err != nil || kept != 3 {
		t.Fatalf("history statistics %d %v", kept, err)
	}
	// The page, its groups, incident, pending domain and maintenance.
	var pages []struct{ ID, Slug, Title string }
	f.decode(f.call(f.admin, "GET", "/api/uptime/pages", nil, 200), &pages)
	if len(pages) != 1 || pages[0].Slug != "public" {
		t.Fatalf("pages %+v", pages)
	}
	var page struct {
		Groups []struct {
			Name     string
			Monitors []struct{ MonitorID string }
		}
		CSS string
	}
	f.decode(f.call(f.admin, "GET", "/api/uptime/pages/"+pages[0].ID, nil, 200), &page)
	if len(page.Groups) != 2 || len(page.Groups[0].Monitors) != 2 || page.Groups[0].Monitors[0].MonitorID != byName["Website"].ID || page.CSS == "" {
		t.Fatalf("page %+v", page)
	}
	var domains []struct{ Hostname, State string }
	f.decode(f.call(f.admin, "GET", "/api/uptime/pages/"+pages[0].ID+"/domains", nil, 200), &domains)
	if len(domains) != 1 || domains[0].State != "pending" {
		t.Fatalf("domains %+v", domains)
	}
	var incidents []struct {
		Title   string
		PageIDs []string `json:"pageIds"`
	}
	f.decode(f.call(f.admin, "GET", "/api/uptime/incidents", nil, 200), &incidents)
	if len(incidents) != 1 || incidents[0].Title != "Slow API" || incidents[0].PageIDs[0] != pages[0].ID {
		t.Fatalf("incidents %+v", incidents)
	}
	var windows []struct {
		Title      string
		MonitorIDs []string `json:"monitorIds"`
	}
	f.decode(f.call(f.admin, "GET", "/api/uptime/maintenance", nil, 200), &windows)
	if len(windows) != 2 {
		t.Fatalf("windows %+v", windows)
	}
	for _, w := range windows {
		if (w.Title == "Weekly patching" && len(w.MonitorIDs) != 1) || (w.Title == "Database upgrade" && len(w.MonitorIDs) != 3) {
			t.Errorf("window %+v", w)
		}
	}

	// Export: secrets only on request; read back, everything exists.
	exported := f.call(f.admin, "GET", "/api/uptime/export", nil, 200)
	for _, secret := range []string{"probe-pass", "proxy-pass", "hooks.slack.com/services", "db-pass"} {
		if strings.Contains(string(exported), secret) {
			t.Errorf("the export carries %s", secret)
		}
	}
	withSecrets := f.call(f.admin, "GET", "/api/uptime/export?secrets=true", nil, 200)
	for _, secret := range []string{"probe-pass", "proxy-pass", "hooks.slack.com/services", "db-pass"} {
		if !strings.Contains(string(withSecrets), secret) {
			t.Errorf("the export with secrets lacks %s", secret)
		}
	}
	var shape map[string]json.RawMessage
	f.decode(exported, &shape)
	for _, key := range []string{"version", "notificationList", "monitorList", "proxyList"} {
		if _, ok := shape[key]; !ok {
			t.Errorf("the export lacks %s", key)
		}
	}
	var again kumaImport
	f.decode(f.call(f.admin, "POST", "/api/uptime/imports", map[string]string{"source": "backup", "file": string(withSecrets)}, 200), &again)
	if len(again.Items) < 40 {
		t.Fatalf("round trip read %d items", len(again.Items))
	}
	for _, it := range again.Items {
		if it.Status != "exists" || it.Action != "skip" {
			t.Errorf("round trip %s: %s %s %v", it.Key, it.Status, it.Action, it.Reasons)
		}
	}
	var list []struct{ ID string }
	f.decode(f.call(f.admin, "GET", "/api/uptime/imports", nil, 200), &list)
	if len(list) != 3 {
		t.Fatalf("%d imports", len(list))
	}
	f.call(f.admin, "DELETE", "/api/uptime/imports/"+again.ID, nil, 200)
	f.call(f.admin, "GET", "/api/uptime/imports/"+again.ID, nil, 404)
}
