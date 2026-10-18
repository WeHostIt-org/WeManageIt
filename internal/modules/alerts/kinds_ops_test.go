package alerts

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type opsReq struct {
	method, path, query string
	header              http.Header
	body                []byte
	json                map[string]any
	form                url.Values
}

func TestKindsOps(t *testing.T) {
	var mu sync.Mutex
	var got []opsReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		q := opsReq{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, header: r.Header.Clone(), body: b}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			json.Unmarshal(b, &q.json)
		} else {
			q.form, _ = url.ParseQuery(string(b))
		}
		mu.Lock()
		got = append(got, q)
		mu.Unlock()
		w.WriteHeader(202)
	}))
	defer srv.Close()
	for _, p := range []*string{&pagerDutyAPI, &opsgenieUSAPI, &opsgenieEUAPI, &jsmOpsAPI, &clickUpAPI, &pushoverAPI, &pushbulletAPI, &twilioAPI, &sendGridAPI, &resendAPI, &brevoAPI} {
		old := *p
		*p = srv.URL
		defer func(p *string, old string) { *p = old }(p, old)
	}
	opsgenieEUAPI = srv.URL + "/eu"

	at := time.Date(2026, 10, 18, 9, 0, 0, 0, time.UTC)
	m := &Module{Now: func() time.Time { return at }}
	alert := Alert{ID: 42, Type: BackupRun, Level: "critical", Environment: "storage-01", ResourceName: "storage-01", Title: "Backup failed: nightly",
		Message: "offsite unreachable", Details: map[string]string{"Policy": "nightly"}, StartedAt: at}
	str := func(v any) string { s, _ := v.(string); return s }
	sub := func(v any, k string) any { o, _ := v.(map[string]any); return o[k] }
	type check func(t *testing.T, event string, r []opsReq)
	one := func(t *testing.T, r []opsReq, method, path string) opsReq {
		t.Helper()
		if len(r) != 1 {
			t.Fatalf("%d requests, want 1", len(r))
		}
		if r[0].method != method || r[0].path != path {
			t.Fatalf("%s %s, want %s %s", r[0].method, r[0].path, method, path)
		}
		return r[0]
	}
	is := func(t *testing.T, what string, got any, want any) {
		t.Helper()
		if got != want {
			t.Errorf("%s = %v, want %v", what, got, want)
		}
	}
	pick := func(event string, open, resolve, test any) any {
		return map[string]any{"open": open, "resolve": resolve, "test": test}[event]
	}
	cases := []struct {
		kind   string
		fields map[string]string
		check  check
	}{
		{"pagerduty", map[string]string{"routingKey": "R1"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/v2/enqueue")
			is(t, "routing_key", q.json["routing_key"], "R1")
			is(t, "event_action", q.json["event_action"], pick(ev, "trigger", "resolve", "trigger"))
			if ev != "test" {
				is(t, "dedup_key", q.json["dedup_key"], "wmi-42")
			}
			if ev == "open" {
				is(t, "severity", sub(q.json["payload"], "severity"), "critical")
				is(t, "source", sub(q.json["payload"], "source"), "storage-01")
			}
		}},
		{"opsgenie", map[string]string{"apiKey": "K1", "region": "eu", "criticalPriority": "P2"}, func(t *testing.T, ev string, r []opsReq) {
			if ev == "resolve" {
				q := one(t, r, "POST", "/eu/v2/alerts/wmi-42/close")
				is(t, "query", q.query, "identifierType=alias")
				is(t, "auth", q.header.Get("Authorization"), "GenieKey K1")
				return
			}
			q := one(t, r, "POST", "/eu/v2/alerts")
			is(t, "priority", q.json["priority"], pick(ev, "P2", nil, "P5"))
			if ev == "open" {
				is(t, "alias", q.json["alias"], "wmi-42")
			}
		}},
		{"jiraservicemanagement", map[string]string{"apiKey": "K2"}, func(t *testing.T, ev string, r []opsReq) {
			path := pick(ev, "/v2/alerts", "/v2/alerts/wmi-42/close", "/v2/alerts").(string)
			q := one(t, r, "POST", path)
			is(t, "auth", q.header.Get("Authorization"), "GenieKey K2")
			if ev == "open" {
				is(t, "priority", q.json["priority"], "P1")
				is(t, "alias", q.json["alias"], "wmi-42")
			}
		}},
		{"splunkoncall", map[string]string{"url": srv.URL + "/integrations/generic/20131114/alert/KEY/", "routingKey": "ops"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/integrations/generic/20131114/alert/KEY/ops")
			is(t, "message_type", q.json["message_type"], pick(ev, "CRITICAL", "RECOVERY", "INFO"))
			if ev != "test" {
				is(t, "entity_id", q.json["entity_id"], "wmi-42")
			}
		}},
		{"squadcast", map[string]string{"url": srv.URL + "/v2/incidents/api/KEY"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/v2/incidents/api/KEY")
			is(t, "status", q.json["status"], pick(ev, "trigger", "resolve", "trigger"))
			if ev != "test" {
				is(t, "event_id", q.json["event_id"], "wmi-42")
			}
		}},
		{"goalert", map[string]string{"url": srv.URL + "/api/v2/generic/incoming?token=T"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/api/v2/generic/incoming")
			is(t, "token", q.query, "token=T")
			is(t, "action", q.json["action"], pick(ev, nil, "close", nil))
			if ev != "test" {
				is(t, "dedup", q.json["dedup"], "wmi-42")
			}
		}},
		{"grafanaoncall", map[string]string{"url": srv.URL + "/integrations/v1/webhook/T/"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/integrations/v1/webhook/T/")
			is(t, "state", q.json["state"], pick(ev, "alerting", "ok", "alerting"))
			if ev != "test" {
				is(t, "alert_uid", q.json["alert_uid"], "wmi-42")
			}
		}},
		{"alerta", map[string]string{"url": srv.URL + "/api", "apiKey": "AK"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/api/alert")
			is(t, "auth", q.header.Get("Authorization"), "Key AK")
			is(t, "environment", q.json["environment"], "Production")
			is(t, "severity", q.json["severity"], pick(ev, "critical", "ok", "informational"))
			is(t, "status", q.json["status"], pick(ev, "open", "closed", "open"))
			if ev != "test" {
				is(t, "event", q.json["event"], "wmi-42")
				is(t, "resource", q.json["resource"], "storage-01")
			}
		}},
		{"signl4", map[string]string{"url": srv.URL + "/webhook/TEAM"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/webhook/TEAM")
			is(t, "status", q.json["X-S4-Status"], pick(ev, "new", "resolved", "new"))
			if ev != "test" {
				is(t, "external id", q.json["X-S4-ExternalID"], "wmi-42")
			}
		}},
		{"keep", map[string]string{"url": srv.URL, "apiKey": "KK"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/alerts/event")
			is(t, "api key", q.header.Get("X-API-KEY"), "KK")
			is(t, "status", q.json["status"], pick(ev, "firing", "resolved", "firing"))
			if ev != "test" {
				is(t, "fingerprint", q.json["fingerprint"], "wmi-42")
			}
		}},
		{"clickup", map[string]string{"token": "pk_1", "listId": "901"}, func(t *testing.T, ev string, r []opsReq) {
			if ev == "resolve" {
				if len(r) != 0 {
					t.Fatalf("resolve sent %d requests", len(r))
				}
				return
			}
			q := one(t, r, "POST", "/api/v2/list/901/task")
			is(t, "auth", q.header.Get("Authorization"), "pk_1")
			if ev == "open" {
				is(t, "name", q.json["name"], "🔴 CRITICAL: Backup failed: nightly")
				is(t, "priority", q.json["priority"], float64(1))
			}
		}},
		{"homeassistant", map[string]string{"url": srv.URL + "/", "token": "HT", "service": "notify.mobile_app_phone"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/api/services/notify/mobile_app_phone")
			is(t, "auth", q.header.Get("Authorization"), "Bearer HT")
			if !strings.Contains(str(q.json["message"]), "offsite unreachable") || str(q.json["title"]) == "" {
				t.Errorf("message %q", q.json["message"])
			}
		}},
		{"pushover", map[string]string{"appToken": "A", "userKey": "U", "device": "phone"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/1/messages.json")
			is(t, "token", q.json["token"], "A")
			is(t, "user", q.json["user"], "U")
			is(t, "device", q.json["device"], "phone")
			is(t, "priority", q.json["priority"], pick(ev, float64(1), float64(0), float64(0)))
		}},
		{"pushbullet", map[string]string{"token": "PB"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/v2/pushes")
			is(t, "token", q.header.Get("Access-Token"), "PB")
			is(t, "type", q.json["type"], "note")
		}},
		{"bark", map[string]string{"url": srv.URL, "deviceKey": "DK"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/push")
			is(t, "device_key", q.json["device_key"], "DK")
			is(t, "group", q.json["group"], "WeManageIt")
			is(t, "level", q.json["level"], pick(ev, "timeSensitive", "active", "active"))
		}},
		{"gorush", map[string]string{"url": srv.URL, "platform": "android", "tokens": "t1, t2"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/api/push")
			notes, _ := q.json["notifications"].([]any)
			if len(notes) != 1 {
				t.Fatalf("notifications %v", q.json["notifications"])
			}
			is(t, "platform", sub(notes[0], "platform"), float64(2))
			if toks, _ := sub(notes[0], "tokens").([]any); len(toks) != 2 || toks[1] != "t2" {
				t.Errorf("tokens %v", toks)
			}
		}},
		{"twilio", map[string]string{"accountSid": "AC0123456789abcdef0123456789abcdef", "authToken": "TT", "from": "+1 555 0100", "to": "+15550101, +44 20 7946 0000"}, func(t *testing.T, ev string, r []opsReq) {
			if len(r) != 2 {
				t.Fatalf("%d requests, want 2", len(r))
			}
			for i, to := range []string{"+15550101", "+442079460000"} {
				q := r[i]
				is(t, "path", q.path, "/2010-04-01/Accounts/AC0123456789abcdef0123456789abcdef/Messages.json")
				is(t, "auth", q.header.Get("Authorization"), opsBasic("AC0123456789abcdef0123456789abcdef", "TT"))
				is(t, "to", q.form.Get("To"), to)
				is(t, "from", q.form.Get("From"), "+15550100")
				if q.form.Get("Body") == "" || len([]rune(q.form.Get("Body"))) > 1600 {
					t.Errorf("body %q", q.form.Get("Body"))
				}
			}
		}},
		{"sendgrid", map[string]string{"apiKey": "SG", "from": "WMI <a@example.com>", "to": "b@example.com,c@example.com"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/v3/mail/send")
			is(t, "auth", q.header.Get("Authorization"), "Bearer SG")
			is(t, "from", sub(q.json["from"], "email"), "a@example.com")
			p, _ := q.json["personalizations"].([]any)
			if len(p) != 1 {
				t.Fatalf("personalizations %v", q.json["personalizations"])
			}
			if to, _ := sub(p[0], "to").([]any); len(to) != 2 || sub(to[1], "email") != "c@example.com" {
				t.Errorf("to %v", to)
			}
		}},
		{"resend", map[string]string{"apiKey": "RS", "from": "a@example.com", "to": "b@example.com"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/emails")
			is(t, "auth", q.header.Get("Authorization"), "Bearer RS")
			is(t, "from", q.json["from"], "<a@example.com>")
			if to, _ := q.json["to"].([]any); len(to) != 1 || to[0] != "b@example.com" {
				t.Errorf("to %v", to)
			}
			if str(q.json["subject"]) == "" || str(q.json["text"]) == "" {
				t.Errorf("subject or text missing")
			}
		}},
		{"brevo", map[string]string{"apiKey": "BV", "from": "a@example.com", "to": "b@example.com"}, func(t *testing.T, ev string, r []opsReq) {
			q := one(t, r, "POST", "/v3/smtp/email")
			is(t, "api-key", q.header.Get("api-key"), "BV")
			is(t, "sender", sub(q.json["sender"], "name"), "WeManageIt")
			is(t, "sender email", sub(q.json["sender"], "email"), "a@example.com")
		}},
	}
	for _, c := range cases {
		k := kindOf(c.kind)
		if k == nil {
			t.Fatalf("%s not registered", c.kind)
		}
		if k.Docs == "" {
			t.Errorf("%s has no docs link", c.kind)
		}
		if err := validateFields(k, c.fields); err != nil {
			t.Fatalf("%s: %v", c.kind, err)
		}
		for _, ev := range []string{"open", "resolve", "test"} {
			t.Run(c.kind+"/"+ev, func(t *testing.T) {
				got = nil
				n := Notification{Event: ev, Alert: alert}
				if ev == "resolve" {
					n.Alert.ResolvedAt = &at
				}
				if ev == "test" {
					n.Alert = Alert{Type: Test, Level: "info", Title: "Test notification from WeManageIt", Message: "offsite unreachable", StartedAt: at}
				}
				if err := m.send(context.Background(), Alerter{Kind: c.kind, Destination: Destination{Fields: c.fields}}, n); err != nil {
					t.Fatal(err)
				}
				c.check(t, ev, got)
			})
		}
	}
}

func TestKindsOpsValidation(t *testing.T) {
	sid := "AC0123456789abcdef0123456789abcdef"
	for _, c := range []struct {
		kind   string
		fields map[string]string
		want   string
	}{
		{"pagerduty", map[string]string{}, "needs integration key"},
		{"pagerduty", map[string]string{"routingKey": "R", "severity": "loud"}, "Severity must be one of"},
		{"opsgenie", map[string]string{"apiKey": "K", "region": "asia"}, "Region must be one of"},
		{"splunkoncall", map[string]string{"url": "ftp://x", "routingKey": "r"}, "REST endpoint URL must be"},
		{"splunkoncall", map[string]string{"url": "https://x", "routingKey": "a/b"}, "Routing key"},
		{"squadcast", map[string]string{"url": "not a url"}, "Webhook URL must be"},
		{"goalert", map[string]string{}, "needs generic api url"},
		{"grafanaoncall", map[string]string{"url": "x"}, "Webhook URL must be"},
		{"signl4", map[string]string{"url": "x"}, "Team webhook URL must be"},
		{"alerta", map[string]string{"url": "https://a", "apiKey": ""}, "needs api key"},
		{"keep", map[string]string{"url": "x", "apiKey": "k"}, "Keep API URL must be"},
		{"clickup", map[string]string{"token": "t", "listId": "a b"}, "List ID"},
		{"homeassistant", map[string]string{"url": "http://ha:8123", "token": "t", "service": "notify.Bad Name"}, "Notify service"},
		{"gorush", map[string]string{"url": "https://g", "platform": "ios", "tokens": "t"}, "topic"},
		{"gorush", map[string]string{"url": "https://g", "platform": "android", "tokens": " , "}, "device token"},
		{"twilio", map[string]string{"accountSid": "nope", "authToken": "t", "from": "+1555", "to": "+15550101"}, "Account SID"},
		{"twilio", map[string]string{"accountSid": sid, "authToken": "t", "from": "abc", "to": "+15550101"}, "From must be"},
		{"twilio", map[string]string{"accountSid": sid, "authToken": "t", "from": "+15550100", "to": "+1555x"}, "not a phone number"},
		{"twilio", map[string]string{"accountSid": sid, "authToken": "t", "from": "+15550100", "to": strings.Repeat("+15550101,", 11)}, "at most 10"},
		{"sendgrid", map[string]string{"apiKey": "k", "from": "nope", "to": "b@example.com"}, "From must be an email"},
		{"resend", map[string]string{"apiKey": "k", "from": "a@example.com", "to": "b@example.com, bad"}, "not an email"},
		{"brevo", map[string]string{"apiKey": "k", "from": "a@example.com", "to": "b@example.com", "cc": "x"}, "no setting"},
	} {
		err := validateFields(kindOf(c.kind), c.fields)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(c.want)) {
			t.Errorf("%s %v: %v, want %q", c.kind, c.fields, err, c.want)
		}
	}
	// A messaging service SID is accepted as sender.
	if err := validateFields(kindOf("twilio"), map[string]string{"accountSid": sid, "authToken": "t", "from": "MG0123", "to": "+15550101"}); err != nil {
		t.Error(err)
	}
}

// Errors from a provider never carry the address, which holds the secret.
func TestKindsOpsErrorsHideSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "nope", 400) }))
	defer srv.Close()
	m := &Module{}
	n := Notification{Event: "open", Alert: Alert{ID: 1, Level: "warning", Title: "x"}}
	err := m.send(context.Background(), Alerter{Kind: "squadcast", Destination: Destination{Fields: map[string]string{"url": srv.URL + "/v2/incidents/api/SECRETKEY"}}}, n)
	if err == nil || strings.Contains(err.Error(), "SECRETKEY") || !strings.Contains(err.Error(), "HTTP 400") {
		t.Fatalf("error %v", err)
	}
	unreachable := Alerter{Kind: "goalert", Destination: Destination{Fields: map[string]string{"url": "http://127.0.0.1:1/api?token=SECRETKEY"}}}
	if err = m.send(context.Background(), unreachable, n); err == nil || strings.Contains(err.Error(), "SECRETKEY") {
		t.Fatalf("error %v", err)
	}
}
