package uptime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/kuma"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

func kumaFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../kuma/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// realKinds reads the Alerter kinds this build registers, as the import
// does through GET /api/alerters/kinds.
func realKinds(t *testing.T) map[string]alertKind {
	t.Helper()
	mux := http.NewServeMux()
	(&alerts.Module{}).Register(mux)
	req := httptest.NewRequest("GET", "/api/alerters/kinds", nil)
	req = req.WithContext(platform.WithUser(context.Background(), platform.User{ID: "u", Username: "admin", Role: "admin"}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var list []alertKind
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) < 20 {
		t.Fatalf("kinds: %d %s", rec.Code, rec.Body.String())
	}
	out := map[string]alertKind{}
	for _, k := range list {
		out[k.Name] = k
	}
	return out
}

func specOf(t *testing.T, m importedMonitor) probe.Spec {
	t.Helper()
	var s probe.Spec
	if err := json.Unmarshal(m.Input.Spec, &s); err != nil {
		t.Fatal(err)
	}
	s.Type = m.Input.Type
	return s
}

func TestKumaMonitors1x(t *testing.T) {
	inv, err := kuma.ParseBackup(kumaFixture(t, "kuma1-backup.json"))
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]importedMonitor{}
	for _, o := range inv.Monitors {
		m := mapKumaMonitor(o, nil)
		if len(m.Reasons) > 0 {
			t.Errorf("%s needs attention: %v", m.Input.Name, m.Reasons)
		}
		s := specOf(t, m)
		// Every checker type validates as saving will (docker needs its
		// environment, set on apply).
		if probe.Known(s.Type) && s.Type != "docker" {
			if err := probe.Validate(&s); err != nil {
				t.Errorf("%s (%s): %v", m.Input.Name, s.Type, err)
			}
		}
		byName[m.Input.Name] = m
	}

	w := byName["Website"]
	ws := specOf(t, w)
	if w.Input.Type != "http" || w.Parent != "1" || w.Proxy != "1" || !slices.Equal(w.Notifications, []string{"1", "2"}) || len(w.Tags) != 1 || w.Tags[0].Name != "Production" || w.Tags[0].Value != "eu" {
		t.Errorf("website refs %+v", w)
	}
	if !*w.Input.CertExpiry || w.Input.MaxRetries != 2 || w.Input.RetryIntervalSeconds != 30 || w.Input.ResendEvery != 10 || w.Input.IntervalSeconds != 60 {
		t.Errorf("website timing %+v", w.Input)
	}
	if ws.TimeoutMs != 48000 || !slices.Equal(ws.AcceptedStatusCodes, []string{"200-299", "301"}) || ws.Headers["X-Check"] != "kuma" ||
		ws.Auth == nil || ws.Auth.Method != "basic" || ws.Auth.Username != "probe" || ws.Auth.Password != "probe-pass" || ws.MaxRedirects == nil || *ws.MaxRedirects != 10 {
		t.Errorf("website spec %+v", ws)
	}
	if s := specOf(t, byName["Shop keyword"]); s.Keyword != "Maintenance" || !s.InvertKeyword {
		t.Errorf("keyword %+v", s)
	}
	api := byName["API health"]
	// Kuma 1.x already evaluates jsonPath with JSONata: kept as it is, with
	// 1.x's equality comparison.
	if s := specOf(t, api); s.JSONQuery != "$.data.status" || s.JSONOperator != "==" || s.ExpectedValue != "ok" || s.Method != "POST" || s.Body != `{"deep": true}` {
		t.Errorf("json query %+v", s)
	}
	if s := specOf(t, byName["API items"]); s.JSONQuery != "items[0].id" {
		t.Errorf("JSONata %q", s.JSONQuery)
	}
	if s := specOf(t, byName["SSH"]); s.Hostname != "bastion.example.org" || s.Port != 22 || byName["SSH"].Input.IntervalSeconds != 120 {
		t.Errorf("port %+v", s)
	}
	if s := specOf(t, byName["Gateway"]); s.PacketSize != 64 || s.Hostname != "10.0.0.1" {
		t.Errorf("ping %+v", s)
	}
	if s := specOf(t, byName["DNS A"]); s.DNSResolveType != "A" || s.DNSResolveServer != "9.9.9.9" || s.Port != 53 {
		t.Errorf("dns %+v", s)
	}
	if p := byName["Nightly backup"]; p.PushToken != "AbCdEf1234GhIjKl5678" || p.Input.IntervalSeconds != 86400 {
		t.Errorf("push %+v", p)
	}
	if d := byName["Postgres container"]; d.DockerHost != "1" || specOf(t, d).Container != "postgres" {
		t.Errorf("docker %+v", d)
	}
	if g := specOf(t, byName["gRPC health"]).GRPC; g == nil || g.Mode != "health" || !g.TLS || g.URL != "grpc.example.org:443" {
		t.Errorf("grpc %+v", g)
	}
	if s := specOf(t, byName["Main database"]); s.DatabaseConnectionString == "" || s.DatabaseQuery != "SELECT 1" {
		t.Errorf("postgres %+v", s)
	}
	if r := specOf(t, byName["RADIUS"]).Radius; r == nil || r.Secret != "shared-secret" || r.CalledStationID != "00-11-22" {
		t.Errorf("radius %+v", r)
	}
	if q := specOf(t, byName["MQTT broker"]).MQTT; q == nil || q.Topic != "devices/status" || q.Password != "mqtt-pass" || q.SuccessMessage != "online" {
		t.Errorf("mqtt %+v", q)
	}
	if k := specOf(t, byName["Kafka"]).Kafka; k == nil || len(k.Brokers) != 2 || k.SASLMechanism != "plain" || k.SASLPassword != "kafka-pass" || !k.SSL {
		t.Errorf("kafka %+v", k)
	}
	if s := specOf(t, byName["Minecraft"]); s.Game != "minecraft" || s.Port != 25565 || !s.GamedigGivenPortOnly {
		t.Errorf("gamedig %+v", s)
	}
	if a := specOf(t, byName["Intranet"]).Auth; a == nil || a.Method != "ntlm" || a.Domain != "CORP" || a.Workstation != "KUMA" {
		t.Errorf("ntlm %+v", a)
	}
	if a := specOf(t, byName["Partner API"]).Auth; a == nil || a.Method != "mtls" || !strings.Contains(a.TLSKey, "PRIVATE KEY") {
		t.Errorf("mtls %+v", a)
	}
	if a := specOf(t, byName["Billing API"]).Auth; a == nil || a.Method != "oauth2-cc" || a.ClientSecret != "oauth-secret" || a.ClientAuthMode != "client_secret_post" {
		t.Errorf("oauth %+v", a)
	}
	if s := specOf(t, byName["Tailnet host"]); s.TailscaleHost != "nas.tail1234.ts.net" {
		t.Errorf("tailscale %+v", s)
	}
	fast := byName["Fast check"]
	if fast.Input.IntervalSeconds != 20 || *fast.Input.Active || specOf(t, fast).TimeoutMs > 16000 || len(fast.Notes) < 2 {
		t.Errorf("fast check %+v %v", fast.Input, fast.Notes)
	}
	// Secrets go to the sealed part when saved.
	spec := map[string]any{}
	_ = json.Unmarshal(w.Input.Spec, &spec)
	if secrets := splitSecrets(spec); secrets["auth.password"] != "probe-pass" || secrets["headers"] == nil {
		t.Errorf("secrets %v", secrets)
	}
}

func TestKumaMonitors2x(t *testing.T) {
	var live struct {
		MonitorList       map[string]map[string]any `json:"monitorList"`
		RemoteBrowserList []kuma.Object             `json:"remoteBrowserList"`
	}
	if err := json.Unmarshal(kumaFixture(t, "kuma2-live.json"), &live); err != nil {
		t.Fatal(err)
	}
	remote := map[string]string{"1": "ws://browserless.internal:3000/chromium?token=rb-token"}
	get := func(id string) importedMonitor { return mapKumaMonitor(kuma.Object(live.MonitorList[id]), remote) }

	if s := specOf(t, get("1")); s.IPFamily != "4" || !s.CacheBust {
		t.Errorf("2.x http %+v", s)
	}
	if s := specOf(t, get("2")); s.JSONQuery != "data.status" || s.JSONOperator != "==" {
		t.Errorf("JSONata kept %+v", s)
	}
	dns := get("3")
	if s := specOf(t, dns); len(s.Conditions) != 2 || s.Conditions[0].Operator != "contains" || !s.Conditions[1].Or || s.DNSResolveType != "MX" {
		t.Errorf("conditions %+v", s.Conditions)
	}
	if !slices.ContainsFunc(dns.Notes, func(n string) bool { return strings.Contains(n, "flattened") }) {
		t.Errorf("no flatten note %v", dns.Notes)
	}
	if s := specOf(t, get("4")); s.SNMP == nil || s.SNMP.Version != "2c" || s.SNMP.Community != "public" || s.SNMP.OID == "" || s.JSONQuery != "$" {
		t.Errorf("snmp %+v", s)
	}
	if s := specOf(t, get("5")); s.RabbitMQ == nil || len(s.RabbitMQ.Nodes) != 2 || s.RabbitMQ.Password != "rabbit-pass" {
		t.Errorf("rabbitmq %+v", s.RabbitMQ)
	}
	if s := specOf(t, get("6")); s.SMTPSecurity != "starttls" || s.Port != 587 {
		t.Errorf("smtp %+v", s)
	}
	if s := specOf(t, get("9")); !strings.HasPrefix(s.RemoteBrowser, "ws://browserless") {
		t.Errorf("remote browser %+v", s)
	}
	if m := get("10"); m.Input.Type != TypeManual || len(m.Reasons) > 0 {
		t.Errorf("manual %+v", m)
	}
	// A type WeManageIt lacks needs attention.
	if m := mapKumaMonitor(kuma.Object{"id": 1.0, "name": "X", "type": "carrier-pigeon"}, nil); len(m.Reasons) == 0 {
		t.Error("unknown type mapped")
	}
	// Kafka AWS IAM needs attention.
	if m := mapKumaMonitor(kuma.Object{"id": 2.0, "name": "K", "type": "kafka-producer", "kafkaProducerBrokers": []any{"k:9092"}, "kafkaProducerTopic": "t",
		"kafkaProducerSaslOptions": map[string]any{"mechanism": "aws"}}, nil); len(m.Reasons) == 0 {
		t.Error("AWS IAM mapped")
	}
}

func TestKumaFieldDetails(t *testing.T) {
	// Kuma's condition operators (server/monitor-conditions/operators.js).
	for in, want := range map[string]string{"equals": "==", "num_equals": "==", "not_equals": "!=", "num_not_equals": "!=", "lt": "<", "lte": "<=", "gt": ">", "gte": ">=", "contains": "contains", "not_ends_with": "not_ends_with"} {
		if got := kumaOperator(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
	for op, want := range map[string]string{"==": "equals", "!=": "not_equals", "<": "lt", "<=": "lte", ">": "gt", ">=": "gte", "contains": "contains"} {
		if got := kumaConditionOperator(op); got != want {
			t.Errorf("export %s: %s", op, got)
		}
	}
	// Basic auth needs authMethod basic; only records older than
	// auth_method fall back to the user name.
	none := specOf(t, mapKumaMonitor(kuma.Object{"id": 1.0, "name": "A", "type": "http", "url": "https://a", "authMethod": nil, "basic_auth_user": "left-over"}, nil))
	old := specOf(t, mapKumaMonitor(kuma.Object{"id": 2.0, "name": "B", "type": "http", "url": "https://b", "basic_auth_user": "u", "basic_auth_pass": "p"}, nil))
	if none.Auth != nil || old.Auth == nil || old.Auth.Method != "basic" {
		t.Errorf("auth fallback %+v %+v", none.Auth, old.Auth)
	}
	// A 2.x JSONata query with an operator.
	q := specOf(t, mapKumaMonitor(kuma.Object{"id": 3.0, "name": "C", "type": "json-query", "url": "https://c", "jsonPath": "$count(items[status='up'])", "jsonPathOperator": ">=", "expectedValue": "2"}, nil))
	if q.JSONQuery != "$count(items[status='up'])" || q.JSONOperator != ">=" || q.ExpectedValue != "2" {
		t.Errorf("json query %+v", q)
	}
}

func TestKumaWindowFromDatabase(t *testing.T) {
	// A MariaDB row: duration in seconds, dates as wall-clock times in the
	// window's zone (read back as UTC values), times as TIME text.
	row := kuma.Object{"id": 1.0, "title": "Patch", "description": "", "strategy": "cron", "active": 1.0, "timezone": "Europe/Berlin",
		"start_date": time.Date(2030, 3, 1, 22, 0, 0, 0, time.UTC), "end_date": nil, "cron": "0 2 * * 0", "duration": 5400.0,
		"start_time": nil, "end_time": nil, "weekdays": "[]", "days_of_month": "[]", "interval_day": nil}
	w, _, reasons := mapKumaWindow(row)
	if len(reasons) > 0 {
		t.Fatalf("reasons %v", reasons)
	}
	if w.DurationMinutes != 90 || w.Timezone != "Europe/Berlin" || w.Starts == nil || w.Starts.Hour() != 22 || w.Starts.Location().String() != "Europe/Berlin" {
		t.Errorf("window %+v starts %v", w, w.Starts)
	}
	// The live list sends durationMinutes, and Sunday as 0.
	live := kuma.Object{"id": 2.0, "title": "Weekly", "strategy": "recurring-weekday", "active": true, "timezone": "UTC", "timezoneOption": "UTC",
		"dateRange": []any{"2025-01-01 00:00:00", nil}, "timeRange": []any{map[string]any{"hours": 2.0, "minutes": 0.0, "seconds": 0.0}, map[string]any{"hours": 4.0, "minutes": 30.0, "seconds": 0.0}},
		"weekdays": []any{0.0, 6.0}, "daysOfMonth": []any{}, "duration": 9000.0, "durationMinutes": 150.0}
	w, _, reasons = mapKumaWindow(live)
	if len(reasons) > 0 || w.StartTime != "02:00" || w.EndTime != "04:30" || !slices.Equal(w.Weekdays, []int{0, 6}) || w.DurationMinutes != 150 {
		t.Errorf("live window %+v %v", w, reasons)
	}
}

func TestKumaProvidersMatchKinds(t *testing.T) {
	kinds := realKinds(t)
	builtinKeys := []string{"url", "token", "chatId", "secret", "targets", "host", "security", "username", "password", "from"}
	for _, p := range kumaProviders {
		if slices.Contains(builtinAlerterKinds, p.Kind) {
			for _, f := range p.Fields {
				if !slices.Contains(builtinKeys, f[1]) {
					t.Errorf("%s: %s is not a destination setting", p.Kuma, f[1])
				}
			}
			continue
		}
		k, ok := kinds[p.Kind]
		if !ok {
			t.Errorf("%s maps to %s, which is not registered", p.Kuma, p.Kind)
			continue
		}
		for _, f := range p.Fields {
			if !slices.ContainsFunc(k.Fields, func(x alertKindField) bool { return x.Key == f[1] }) {
				t.Errorf("%s: %s has no field %s", p.Kuma, p.Kind, f[1])
			}
		}
	}
}

func TestKumaNotifications(t *testing.T) {
	kinds := realKinds(t)
	inv, err := kuma.ParseBackup(kumaFixture(t, "kuma1-backup.json"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]alerterDraft{}
	attention := map[string][]string{}
	notes := map[string][]string{}
	for _, o := range inv.Notifications {
		a, n, reasons := mapKumaNotification(o, kinds, "")
		got[a.Name] = a
		notes[a.Name] = n
		if len(reasons) > 0 {
			attention[a.Name] = reasons
		}
	}
	for _, name := range []string{"Apprise", "Nostr", "Carrier pigeon"} {
		if len(attention[name]) == 0 {
			t.Errorf("%s does not need attention", name)
		}
	}
	if len(attention) != 3 {
		t.Errorf("attention: %v", attention)
	}
	check := func(name, kind string, ok func(d alerterDest) bool) {
		t.Helper()
		a := got[name]
		if a.Kind != kind || !ok(a.Destination) {
			t.Errorf("%s: %s %+v", name, a.Kind, a.Destination)
		}
	}
	check("Discord ops", "discord", func(d alerterDest) bool { return d.URL == "https://discord.com/api/webhooks/123/abc" })
	check("Slack alerts", "slack", func(d alerterDest) bool { return strings.HasPrefix(d.URL, "https://hooks.slack.com") })
	check("Telegram", "telegram", func(d alerterDest) bool {
		return d.Token == "123456:ABC-DEF" && d.ChatID == "-100123456" && d.URL == ""
	})
	check("Email ops", "email", func(d alerterDest) bool {
		return d.Host == "smtp.example.org" && d.Port == 465 && d.Security == "tls" && d.From == "Kuma <kuma@example.org>" && slices.Equal(d.To, []string{"ops@example.org", "lead@example.org"}) && d.Password == "mail-pass"
	})
	check("Webhook", "webhook", func(d alerterDest) bool {
		return d.URL == "https://hooks.example.org/kuma" && d.Headers["Authorization"] == "Bearer hook-token"
	})
	check("ntfy", "ntfy", func(d alerterDest) bool { return d.URL == "https://ntfy.sh/kuma-alerts" && d.Token == "tk_abc" })
	check("PagerDuty", "pagerduty", func(d alerterDest) bool { return d.Fields["routingKey"] == "pd-routing-key" })
	check("Teams", "teams", func(d alerterDest) bool {
		return strings.HasPrefix(d.Fields["webhookUrl"], "https://example.webhook.office.com")
	})
	check("Pushover", "pushover", func(d alerterDest) bool {
		return d.Fields["userKey"] == "user-key" && d.Fields["appToken"] == "app-token"
	})
	check("SMS (46elks)", "46elks", func(d alerterDest) bool {
		return d.Fields["username"] == "u123" && d.Fields["password"] == "elks-secret" && d.Fields["from"] == "Kuma" && d.Fields["to"] == "+46700000000"
	})
	check("Mattermost", "slack", func(d alerterDest) bool { return d.URL == "https://chat.example.org/hooks/abc" })
	check("Gotify", "gotify", func(d alerterDest) bool { return d.URL == "https://gotify.example.org" && d.Token == "gotify-token" })
	check("Matrix", "matrix", func(d alerterDest) bool {
		return d.Fields["roomId"] == "!room:example.org" && d.Fields["accessToken"] == "matrix-token"
	})
	check("WeCom", "wecom", func(d alerterDest) bool { return strings.HasSuffix(d.Fields["webhookUrl"], "key=wecom-key") })
	check("Bark", "bark", func(d alerterDest) bool {
		return d.Fields["url"] == "https://api.day.app" && d.Fields["deviceKey"] == "device-key-123" && d.Fields["group"] == "Kuma"
	})
	check("Signal", "signal", func(d alerterDest) bool {
		return d.Fields["number"] == "+15550000" && d.Fields["recipients"] == "+15551111"
	})
	check("Opsgenie", "opsgenie", func(d alerterDest) bool { return d.Fields["apiKey"] == "og-key" })
	if got["Opsgenie"].Enabled || !got["Discord ops"].UptimeDefault || got["Slack alerts"].UptimeDefault {
		t.Error("active or default not kept")
	}
	if a := got["Discord ops"]; !slices.Equal(a.Types, []string{"uptime_monitor", "uptime_certificate"}) || !a.SendResolved || a.MinLevel != "info" {
		t.Errorf("rules %+v", a)
	}
	if !slices.ContainsFunc(notes["Webhook"], func(n string) bool { return strings.Contains(n, "custom body") }) {
		t.Errorf("webhook notes %v", notes["Webhook"])
	}
	// With an Apprise API address, Kuma's Apprise URL becomes the target.
	for _, o := range inv.Notifications {
		if o.Str("type") == "apprise" {
			a, _, reasons := mapKumaNotification(o, kinds, "http://apprise:8000/notify")
			if len(reasons) > 0 || a.Destination.URL != "http://apprise:8000/notify" || a.Destination.Targets != "mailto://user:pass@example.org" {
				t.Errorf("apprise %+v %v", a, reasons)
			}
		}
	}
	// A provider whose required setting is missing needs attention.
	if _, _, reasons := mapKumaNotification(kuma.Object{"id": 1.0, "name": "PD", "type": "PagerDuty"}, kinds, ""); len(reasons) == 0 {
		t.Error("PagerDuty without a key mapped")
	}
	// Every kind maps back for the export, with secrets only on request.
	for name, a := range got {
		if len(attention[name]) > 0 {
			continue
		}
		cfg, ok := kumaNotificationConfig(a.Name, a.Kind, a.Enabled, a.UptimeDefault, a.Destination, kinds, true)
		if !ok {
			t.Errorf("%s does not export", name)
			continue
		}
		raw, _ := json.Marshal(cfg)
		var flat kuma.Object
		_ = json.Unmarshal(raw, &flat)
		back, _, reasons := mapKumaNotification(flat, kinds, "")
		if len(reasons) > 0 || back.Kind != a.Kind {
			t.Errorf("%s round trip: %s %v", name, back.Kind, reasons)
		}
	}
	cfg, _ := kumaNotificationConfig("D", "discord", true, false, alerterDest{URL: "https://discord.com/api/webhooks/1/x"}, kinds, false)
	if _, leaked := cfg["discordWebhookUrl"]; leaked {
		t.Error("the webhook address was exported without secrets")
	}
}

func TestKumaWindowsAndPages(t *testing.T) {
	var live struct {
		MaintenanceList map[string]map[string]any `json:"maintenanceList"`
		StatusPageList  map[string]map[string]any `json:"statusPageList"`
	}
	if err := json.Unmarshal(kumaFixture(t, "kuma2-live.json"), &live); err != nil {
		t.Fatal(err)
	}
	w, _, reasons := mapKumaWindow(kuma.Object(live.MaintenanceList["1"]))
	if len(reasons) > 0 || w.Strategy != "recurring-weekday" || !slices.Equal(w.Weekdays, []int{0}) || w.StartTime != "02:00" || w.EndTime != "04:30" || w.Timezone != "Europe/Berlin" {
		t.Errorf("weekly %+v %v", w, reasons)
	}
	single, _, reasons := mapKumaWindow(kuma.Object(live.MaintenanceList["2"]))
	if len(reasons) > 0 || single.Starts == nil || single.Ends == nil || single.Ends.Sub(*single.Starts).Hours() != 3 {
		t.Errorf("single %+v %v", single, reasons)
	}
	// The database's columns read the same.
	db, notes, reasons := mapKumaWindow(kuma.Object{"title": "Month end", "strategy": "recurring-day-of-month", "start_time": "23:00:00", "end_time": "01:00:00",
		"days_of_month": `[1,"lastDay1","lastDay2"]`, "timezone": "SAME_AS_SERVER", "start_date": "2025-01-01 00:00:00"})
	if len(reasons) > 0 || !slices.Equal(db.DaysOfMonth, []int{1, -1}) || db.StartTime != "23:00" || db.Timezone != "UTC" || len(notes) != 2 {
		t.Errorf("db window %+v %v %v", db, notes, reasons)
	}
	if _, _, reasons := mapKumaWindow(kuma.Object{"title": "Broken", "strategy": "single"}); len(reasons) == 0 {
		t.Error("a single window without dates mapped")
	}

	page := kuma.StatusPage{Config: kuma.Object(live.StatusPageList["1"])}
	in, notes, reasons := mapKumaPage(page)
	if len(reasons) > 0 || in.Slug != "public" || in.Theme != "dark" || in.Footer != "Run by Ops" || in.CSS == "" || in.Options.ShowPoweredBy || !in.Options.ShowTags ||
		!in.Options.ShowCertExpiry || in.Options.RefreshSeconds != 300 || in.Options.Analytics == nil || in.Options.Analytics.ID != "G-ABC123" {
		t.Errorf("page %+v %v", in, reasons)
	}
	if !slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, "logo") }) {
		t.Errorf("no logo note %v", notes)
	}
	// Self-hosted analytics need an integrity hash Kuma never has: skipped,
	// with a note, so the page still imports.
	selfHosted, notes, reasons := mapKumaPage(kuma.StatusPage{Config: kuma.Object{"slug": "umami", "title": "Umami", "analyticsId": "94db1cb1-74f4-4a40-ad6c-962362670409",
		"analyticsType": "umami", "analyticsScriptUrl": "https://umami.example.com/script.js"}})
	if len(reasons) > 0 || selfHosted.Options.Analytics != nil || !slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, "Analytics skipped: add an integrity hash") }) {
		t.Errorf("self-hosted analytics %+v %v %v", selfHosted.Options.Analytics, notes, reasons)
	}
	if _, _, reasons := mapKumaPage(kuma.StatusPage{Config: kuma.Object{"slug": "api", "title": "Reserved"}}); len(reasons) == 0 {
		t.Error("reserved slug mapped")
	}
	inc := mapKumaIncident(kuma.Object{"title": "Slow", "content": "Looking", "style": "danger"})
	if inc.Style != "danger" || inc.State != "investigating" || !*inc.Pinned || inc.Body != "Looking" {
		t.Errorf("incident %+v", inc)
	}
	px, reasons := mapKumaProxy(kuma.Object{"protocol": "socks5", "host": "proxy.internal", "port": 1080.0, "auth": true, "username": "u", "password": "p", "default": true})
	if len(reasons) > 0 || px.Name != "socks5://proxy.internal:1080" || px.Password != "p" || !px.Default {
		t.Errorf("proxy %+v %v", px, reasons)
	}
}
