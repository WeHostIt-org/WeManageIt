package alerts

// Incident, push, SMS and email API destinations, after Uptime Kuma's
// notification providers. Incident tools open an incident on "open" and
// close it on "resolve" through a stable key (see opsKey).

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Hosted API base URLs; tests point them at local servers.
var (
	pagerDutyAPI  = "https://events.pagerduty.com"
	opsgenieUSAPI = "https://api.opsgenie.com"
	opsgenieEUAPI = "https://api.eu.opsgenie.com"
	jsmOpsAPI     = "https://api.atlassian.com/jsm/ops/integration"
	clickUpAPI    = "https://api.clickup.com"
	pushoverAPI   = "https://api.pushover.net"
	pushbulletAPI = "https://api.pushbullet.com"
	twilioAPI     = "https://api.twilio.com"
	sendGridAPI   = "https://api.sendgrid.com"
	resendAPI     = "https://api.resend.com"
	brevoAPI      = "https://api.brevo.com"
)

// opsKey is the deduplication key shared by an alert's open and resolve
// notifications, so a resolve closes the incident the open created. Tests
// get a key of their own each time.
func opsKey(n Notification) string {
	if n.Event == "test" || n.Alert.ID == 0 {
		return fmt.Sprintf("wmi-test-%d", n.Alert.StartedAt.Unix())
	}
	return fmt.Sprintf("wmi-%d", n.Alert.ID)
}

// opsCut shortens s to at most max characters, ending with an ellipsis.
func opsCut(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

// opsSource names where the alert comes from.
func opsSource(n Notification) string {
	for _, s := range []string{n.Alert.ResourceName, n.Alert.Environment} {
		if s != "" {
			return s
		}
	}
	return "WeManageIt"
}

// opsDetails are the alert's facts for tools that keep key/value details.
func opsDetails(n Notification) map[string]string {
	out := map[string]string{}
	for k, v := range n.Alert.Details {
		out[k] = v
	}
	if n.Alert.Message != "" {
		out["Message"] = n.Alert.Message
	}
	if n.Alert.Environment != "" {
		out["Environment"] = n.Alert.Environment
	}
	if n.Alert.ResourceName != "" {
		out["Resource"] = n.Alert.ResourceName
	}
	if n.Alert.Type != "" {
		out["Type"] = n.Alert.Type
	}
	out["Level"] = n.Alert.Level
	return out
}

// opsList splits a comma, semicolon or newline separated list.
func opsList(s string) []string {
	out := []string{}
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func opsURL(f map[string]string, key, label string) error {
	return checkURL(f[key], label, false)
}

// opsEmails parses a list of addresses.
func opsEmails(list, label string, max int) ([]string, error) {
	out := []string{}
	for _, s := range opsList(list) {
		a, err := mail.ParseAddress(s)
		if err != nil {
			return nil, fmt.Errorf("%s: %q is not an email address", label, s)
		}
		out = append(out, a.Address)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s needs an email address", label)
	}
	if len(out) > max {
		return nil, fmt.Errorf("%s takes at most %d addresses", label, max)
	}
	return out, nil
}

func opsSender(s, label string) (*mail.Address, error) {
	a, err := mail.ParseAddress(strings.TrimSpace(s))
	if err != nil {
		return nil, fmt.Errorf("%s must be an email address", label)
	}
	return a, nil
}

var (
	opsPhoneRe   = regexp.MustCompile(`^\+?[0-9]{5,16}$`)
	opsListIDRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	opsServiceRe = regexp.MustCompile(`^[a-z0-9_]{1,100}$`)
	opsSidRe     = regexp.MustCompile(`^AC[0-9a-fA-F]{32}$`)
)

// opsPhone checks a phone number loosely: an optional + and digits, with
// spaces, dashes, dots and brackets ignored.
func opsPhone(s string) (string, error) {
	p := strings.NewReplacer(" ", "", "-", "", ".", "", "(", "", ")", "").Replace(strings.TrimSpace(s))
	if !opsPhoneRe.MatchString(p) {
		return "", fmt.Errorf("%q is not a phone number", s)
	}
	return p, nil
}

func opsBasic(user, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}

func init() {
	// Incident tools.
	RegisterKind(&Kind{Name: "pagerduty", Label: "PagerDuty", Group: "incident", Docs: "https://developer.pagerduty.com/docs/events-api-v2-overview",
		Fields: []KindField{
			{Key: "routingKey", Label: "Integration key", Type: "secret", Required: true, Hint: "The Events API v2 integration (routing) key of a PagerDuty service"},
			{Key: "severity", Label: "Severity", Type: "select", Options: []string{"auto", "critical", "error", "warning", "info"}, Default: "auto", Hint: "auto uses the alert's level"},
		},
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			event := map[string]any{"routing_key": f["routingKey"], "dedup_key": opsKey(n), "event_action": "trigger"}
			if n.Event == "resolve" {
				event["event_action"] = "resolve"
			} else {
				severity := f["severity"]
				if severity == "" || severity == "auto" {
					severity = map[string]string{"critical": "critical", "warning": "warning", "info": "info"}[n.Alert.Level]
				}
				if severity == "" {
					severity = "info"
				}
				payload := map[string]any{"summary": opsCut(n.title(), 1024), "source": opsSource(n), "severity": severity,
					"timestamp": n.Alert.StartedAt.UTC().Format(time.RFC3339), "custom_details": opsDetails(n)}
				if n.Alert.Type != "" {
					payload["class"] = n.Alert.Type
				}
				if n.Alert.ResourceName != "" {
					payload["component"] = n.Alert.ResourceName
				}
				event["payload"] = payload
				event["client"] = "WeManageIt"
			}
			return postJSON(ctx, m, pagerDutyAPI+"/v2/enqueue", nil, event)
		}})

	priorities := []string{"P1", "P2", "P3", "P4", "P5"}
	priorityFields := []KindField{
		{Key: "criticalPriority", Label: "Priority for critical alerts", Type: "select", Options: priorities, Default: "P1"},
		{Key: "warningPriority", Label: "Priority for warnings", Type: "select", Options: priorities, Default: "P3"},
		{Key: "infoPriority", Label: "Priority for info alerts", Type: "select", Options: priorities, Default: "P5"},
	}
	RegisterKind(&Kind{Name: "opsgenie", Label: "Opsgenie", Group: "incident", Docs: "https://docs.opsgenie.com/docs/alert-api",
		Fields: append([]KindField{
			{Key: "apiKey", Label: "API key", Type: "secret", Required: true, Hint: "The key of an API integration in Opsgenie"},
			{Key: "region", Label: "Region", Type: "select", Options: []string{"us", "eu"}, Default: "us"},
		}, priorityFields...),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			base := opsgenieUSAPI
			if f["region"] == "eu" {
				base = opsgenieEUAPI
			}
			return opsgenieSend(ctx, m, base, f, n)
		}})
	RegisterKind(&Kind{Name: "jiraservicemanagement", Label: "Jira Service Management", Group: "incident",
		Docs: "https://support.atlassian.com/jira-service-management-cloud/docs/integrate-with-api/",
		Fields: append([]KindField{
			{Key: "apiKey", Label: "API key", Type: "secret", Required: true, Hint: "The key of an API integration under Operations in Jira Service Management"},
			{Key: "apiUrl", Label: "API URL", Type: "url", Placeholder: "https://api.atlassian.com/jsm/ops/integration", Hint: "Leave empty for Atlassian cloud"},
		}, priorityFields...),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			base := strings.TrimRight(f["apiUrl"], "/")
			if base == "" {
				base = jsmOpsAPI
			}
			return opsgenieSend(ctx, m, base, f, n)
		}})

	RegisterKind(&Kind{Name: "splunkoncall", Label: "Splunk On-Call (VictorOps)", Group: "incident",
		Docs: "https://help.victorops.com/knowledge-base/rest-endpoint-integration-guide/",
		Fields: []KindField{
			{Key: "url", Label: "REST endpoint URL", Type: "secret", Required: true, Placeholder: "https://alert.victorops.com/integrations/generic/20131114/alert/…",
				Hint: "From Integrations → REST Endpoint, without the routing key at the end"},
			{Key: "routingKey", Label: "Routing key", Type: "text", Required: true},
		},
		Validate: func(f map[string]string) error {
			if strings.ContainsAny(f["routingKey"], "/?# ") {
				return errors.New("Routing key must be one word")
			}
			return opsURL(f, "url", "REST endpoint URL")
		},
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			kind := map[string]string{"critical": "CRITICAL", "warning": "WARNING"}[n.Alert.Level]
			if kind == "" || n.Event == "test" {
				kind = "INFO"
			}
			if n.Event == "resolve" {
				kind = "RECOVERY"
			}
			address := strings.TrimRight(f["url"], "/") + "/" + url.PathEscape(f["routingKey"])
			return postJSON(ctx, m, address, nil, map[string]any{"message_type": kind, "entity_id": opsKey(n), "entity_display_name": opsCut(n.title(), 512),
				"state_message": n.body(), "monitoring_tool": "WeManageIt", "state_start_time": n.Alert.StartedAt.Unix()})
		}})

	RegisterKind(&Kind{Name: "squadcast", Label: "Squadcast", Group: "incident", Docs: "https://support.squadcast.com/integrations/incident-webhook-incident-webhook-api",
		Fields:   []KindField{{Key: "url", Label: "Webhook URL", Type: "secret", Required: true, Hint: "The Incident Webhook URL of a Squadcast service"}},
		Validate: func(f map[string]string) error { return opsURL(f, "url", "Webhook URL") },
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			status := "trigger"
			if n.Event == "resolve" {
				status = "resolve"
			}
			tags := map[string]string{"source": "WeManageIt", "level": n.Alert.Level}
			if n.Alert.Type != "" {
				tags["type"] = n.Alert.Type
			}
			return postJSON(ctx, m, f["url"], nil, map[string]any{"message": opsCut(n.title(), 250), "description": n.body(), "status": status, "event_id": opsKey(n), "tags": tags})
		}})

	RegisterKind(&Kind{Name: "goalert", Label: "GoAlert", Group: "incident", Docs: "https://goalert.me/docs",
		Fields: []KindField{{Key: "url", Label: "Generic API URL", Type: "secret", Required: true, Placeholder: "https://goalert.example.com/api/v2/generic/incoming?token=…",
			Hint: "The URL of a Generic API integration key, with its token"}},
		Validate: func(f map[string]string) error { return opsURL(f, "url", "Generic API URL") },
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			payload := map[string]any{"summary": opsCut(n.title(), 255), "details": n.body(), "dedup": opsKey(n)}
			if n.Event == "resolve" {
				payload["action"] = "close"
			}
			return postJSON(ctx, m, f["url"], nil, payload)
		}})

	RegisterKind(&Kind{Name: "grafanaoncall", Label: "Grafana OnCall", Group: "incident",
		Docs:     "https://grafana.com/docs/oncall/latest/configure/integrations/references/webhook/",
		Fields:   []KindField{{Key: "url", Label: "Webhook URL", Type: "secret", Required: true, Hint: "The URL of a Webhook integration in Grafana OnCall"}},
		Validate: func(f map[string]string) error { return opsURL(f, "url", "Webhook URL") },
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			state := "alerting"
			if n.Event == "resolve" {
				state = "ok"
			}
			return postJSON(ctx, m, f["url"], nil, map[string]any{"alert_uid": opsKey(n), "title": opsCut(n.title(), 500), "message": n.body(), "state": state})
		}})

	RegisterKind(&Kind{Name: "alerta", Label: "Alerta", Group: "incident", Docs: "https://docs.alerta.io/api/reference.html#create-an-alert",
		Fields: []KindField{
			{Key: "url", Label: "API URL", Type: "url", Required: true, Placeholder: "https://alerta.example.com/api"},
			{Key: "apiKey", Label: "API key", Type: "secret", Required: true},
			{Key: "environment", Label: "Environment", Type: "text", Default: "Production", Hint: "One of the environments Alerta allows"},
		},
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			// Alerta deduplicates on environment, resource and event; an
			// alert sent again with a normal severity and closed status
			// closes it.
			severity, status := map[string]string{"critical": "critical", "warning": "warning"}[n.Alert.Level], "open"
			if severity == "" {
				severity = "informational"
			}
			if n.Event == "resolve" {
				severity, status = "ok", "closed"
			}
			group := n.Alert.Type
			if group == "" {
				group = "WeManageIt"
			}
			attributes := map[string]string{}
			for k, v := range opsDetails(n) {
				attributes[k] = v
			}
			return postJSON(ctx, m, strings.TrimRight(f["url"], "/")+"/alert", map[string]string{"Authorization": "Key " + f["apiKey"]}, map[string]any{
				"resource": opsSource(n), "event": opsKey(n), "environment": f["environment"], "severity": severity, "status": status,
				"service": []string{"WeManageIt"}, "group": group, "value": n.Alert.Level, "text": opsCut(n.title(), 1000),
				"origin": "WeManageIt", "type": "wemanageitAlert", "attributes": attributes, "rawData": n.body()})
		}})

	RegisterKind(&Kind{Name: "signl4", Label: "SIGNL4", Group: "incident", Docs: "https://docs.signl4.com/integrations/webhook/webhook.html",
		Fields:   []KindField{{Key: "url", Label: "Team webhook URL", Type: "secret", Required: true, Placeholder: "https://connect.signl4.com/webhook/…"}},
		Validate: func(f map[string]string) error { return opsURL(f, "url", "Team webhook URL") },
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			status := "new"
			if n.Event == "resolve" {
				status = "resolved"
			}
			return postJSON(ctx, m, f["url"], nil, map[string]any{"Title": opsCut(n.title(), 500), "Message": n.body(), "Level": n.Alert.Level,
				"X-S4-ExternalID": opsKey(n), "X-S4-Status": status, "X-S4-Service": "WeManageIt", "X-S4-SourceSystem": "WeManageIt"})
		}})

	RegisterKind(&Kind{Name: "keep", Label: "Keep", Group: "incident", Docs: "https://docs.keephq.dev/",
		Fields: []KindField{
			{Key: "url", Label: "Keep API URL", Type: "url", Required: true, Default: "https://api.keephq.dev"},
			{Key: "apiKey", Label: "API key", Type: "secret", Required: true},
		},
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			status := "firing"
			if n.Event == "resolve" {
				status = "resolved"
			}
			severity := map[string]string{"critical": "critical", "warning": "warning"}[n.Alert.Level]
			if severity == "" {
				severity = "info"
			}
			labels := opsDetails(n)
			return postJSON(ctx, m, strings.TrimRight(f["url"], "/")+"/alerts/event", map[string]string{"X-API-KEY": f["apiKey"]}, map[string]any{
				"id": opsKey(n), "fingerprint": opsKey(n), "name": opsCut(n.title(), 500), "status": status, "severity": severity,
				"description": n.body(), "message": n.Alert.Message, "source": []string{"wemanageit"}, "service": opsSource(n),
				"environment": n.Alert.Environment, "lastReceived": m.now().UTC().Format(time.RFC3339), "labels": labels})
		}})

	// ClickUp has no alert lifecycle: a task is created for each opened alert
	// (and test). A resolve sends nothing, because finding the task again
	// would need a tag created in the user's space for every alert.
	RegisterKind(&Kind{Name: "clickup", Label: "ClickUp", Group: "incident", Docs: "https://developer.clickup.com/reference/createtask",
		Fields: []KindField{
			{Key: "token", Label: "API token", Type: "secret", Required: true, Hint: "A personal API token (pk_…) from ClickUp settings → Apps"},
			{Key: "listId", Label: "List ID", Type: "text", Required: true, Hint: "The number at the end of the list's URL"},
		},
		Validate: func(f map[string]string) error {
			if !opsListIDRe.MatchString(f["listId"]) {
				return errors.New("List ID must be the list's ID, such as 901234567")
			}
			return nil
		},
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			if n.Event == "resolve" {
				return nil
			}
			priority := map[string]int{"critical": 1, "warning": 2}[n.Alert.Level]
			if priority == 0 {
				priority = 3
			}
			return postJSON(ctx, m, clickUpAPI+"/api/v2/list/"+url.PathEscape(f["listId"])+"/task", map[string]string{"Authorization": f["token"]},
				map[string]any{"name": opsCut(n.title(), 500), "description": n.body(), "priority": priority})
		}})

	RegisterKind(&Kind{Name: "homeassistant", Label: "Home Assistant", Group: "incident", Docs: "https://developers.home-assistant.io/docs/api/rest/",
		Fields: []KindField{
			{Key: "url", Label: "Home Assistant URL", Type: "url", Required: true, Placeholder: "http://homeassistant.local:8123"},
			{Key: "token", Label: "Long-lived access token", Type: "secret", Required: true, Hint: "Create one on your Home Assistant profile page, under Security"},
			{Key: "service", Label: "Notify service", Type: "text", Required: true, Placeholder: "notify.mobile_app_phone"},
		},
		Validate: func(f map[string]string) error {
			if !opsServiceRe.MatchString(strings.TrimPrefix(f["service"], "notify.")) {
				return errors.New("Notify service must be a service name such as notify.mobile_app_phone")
			}
			return nil
		},
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			address := strings.TrimRight(f["url"], "/") + "/api/services/notify/" + strings.TrimPrefix(f["service"], "notify.")
			return postJSON(ctx, m, address, map[string]string{"Authorization": "Bearer " + f["token"]}, map[string]any{"title": n.title(), "message": n.body()})
		}})

	// Push.
	RegisterKind(&Kind{Name: "pushover", Label: "Pushover", Group: "push", Docs: "https://pushover.net/api",
		Fields: []KindField{
			{Key: "appToken", Label: "Application token", Type: "secret", Required: true, Hint: "Register an application at pushover.net/apps"},
			{Key: "userKey", Label: "User or group key", Type: "secret", Required: true},
			{Key: "device", Label: "Device", Type: "text", Hint: "Leave empty to send to all of the user's devices"},
			{Key: "sound", Label: "Sound", Type: "text", Placeholder: "pushover"},
		},
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			priority := map[string]int{"critical": 1, "warning": 0, "info": -1}[n.Alert.Level]
			if n.Event != "open" {
				priority = 0
			}
			payload := map[string]any{"token": f["appToken"], "user": f["userKey"], "title": opsCut(n.title(), 250), "message": opsCut(n.body(), 1024),
				"priority": priority, "timestamp": n.Alert.StartedAt.Unix()}
			if f["device"] != "" {
				payload["device"] = f["device"]
			}
			if f["sound"] != "" {
				payload["sound"] = f["sound"]
			}
			return postJSON(ctx, m, pushoverAPI+"/1/messages.json", nil, payload)
		}})

	RegisterKind(&Kind{Name: "pushbullet", Label: "Pushbullet", Group: "push", Docs: "https://docs.pushbullet.com/#create-push",
		Fields: []KindField{{Key: "token", Label: "Access token", Type: "secret", Required: true, Hint: "From Pushbullet settings → Account"}},
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			return postJSON(ctx, m, pushbulletAPI+"/v2/pushes", map[string]string{"Access-Token": f["token"]}, map[string]any{"type": "note", "title": n.title(), "body": n.body()})
		}})

	RegisterKind(&Kind{Name: "bark", Label: "Bark", Group: "push", Docs: "https://bark.day.app/#/tutorial",
		Fields: []KindField{
			{Key: "url", Label: "Server URL", Type: "url", Required: true, Default: "https://api.day.app"},
			{Key: "deviceKey", Label: "Device key", Type: "secret", Required: true, Hint: "The key shown in the Bark app"},
			{Key: "group", Label: "Group", Type: "text", Default: "WeManageIt"},
		},
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			level := map[string]string{"critical": "timeSensitive", "warning": "active", "info": "passive"}[n.Alert.Level]
			if n.Event != "open" {
				level = "active"
			}
			return postJSON(ctx, m, strings.TrimRight(f["url"], "/")+"/push", nil, map[string]any{"device_key": f["deviceKey"], "title": opsCut(n.title(), 200),
				"body": opsCut(n.body(), 2000), "group": f["group"], "level": level})
		}})

	RegisterKind(&Kind{Name: "gorush", Label: "Gorush", Group: "push", Docs: "https://github.com/appleboy/gorush#web-api",
		Fields: []KindField{
			{Key: "url", Label: "Gorush server URL", Type: "url", Required: true, Placeholder: "https://gorush.example.com"},
			{Key: "platform", Label: "Platform", Type: "select", Options: []string{"ios", "android", "huawei"}, Default: "ios"},
			{Key: "tokens", Label: "Device tokens", Type: "secret", Required: true, Hint: "Separate several tokens with commas"},
			{Key: "topic", Label: "Topic", Type: "text", Hint: "The app's bundle ID; iOS needs it"},
		},
		Validate: func(f map[string]string) error {
			if len(opsList(f["tokens"])) == 0 {
				return errors.New("Gorush needs a device token")
			}
			if f["platform"] == "ios" && f["topic"] == "" {
				return errors.New("iOS needs the app's bundle ID as topic")
			}
			return nil
		},
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			platform := map[string]int{"ios": 1, "android": 2, "huawei": 3}[f["platform"]]
			note := map[string]any{"tokens": opsList(f["tokens"]), "platform": platform, "title": opsCut(n.title(), 200), "message": opsCut(n.body(), 2000)}
			if f["topic"] != "" {
				note["topic"] = f["topic"]
			}
			if n.Event == "open" && n.Alert.Level == "critical" {
				note["priority"] = "high"
			}
			return postJSON(ctx, m, strings.TrimRight(f["url"], "/")+"/api/push", nil, map[string]any{"notifications": []any{note}})
		}})

	// SMS.
	RegisterKind(&Kind{Name: "twilio", Label: "Twilio SMS", Group: "sms", Docs: "https://www.twilio.com/docs/messaging/api/message-resource#create-a-message-resource",
		Fields: []KindField{
			{Key: "accountSid", Label: "Account SID", Type: "text", Required: true, Placeholder: "AC…"},
			{Key: "authToken", Label: "Auth token", Type: "secret", Required: true},
			{Key: "from", Label: "From", Type: "text", Required: true, Hint: "A Twilio phone number, or a Messaging Service SID (MG…)"},
			{Key: "to", Label: "To", Type: "text", Required: true, Hint: "Up to 10 phone numbers with country code, separated by commas"},
		},
		Validate: func(f map[string]string) error {
			if !opsSidRe.MatchString(f["accountSid"]) {
				return errors.New("Account SID must start with AC and have 34 characters")
			}
			if !strings.HasPrefix(f["from"], "MG") {
				if _, err := opsPhone(f["from"]); err != nil {
					return errors.New("From must be a phone number or a Messaging Service SID")
				}
			}
			_, err := opsTwilioTo(f["to"])
			return err
		},
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			to, err := opsTwilioTo(f["to"])
			if err != nil {
				return err
			}
			address := twilioAPI + "/2010-04-01/Accounts/" + url.PathEscape(f["accountSid"]) + "/Messages.json"
			headers := map[string]string{"Authorization": opsBasic(f["accountSid"], f["authToken"])}
			text := opsCut(n.title()+"\n\n"+n.body(), 1600)
			failed := []string{}
			for i, number := range to {
				form := url.Values{"To": {number}, "Body": {text}}
				if strings.HasPrefix(f["from"], "MG") {
					form.Set("MessagingServiceSid", f["from"])
				} else {
					from, _ := opsPhone(f["from"])
					form.Set("From", from)
				}
				if err := m.post(ctx, address, headers, []byte(form.Encode()), "application/x-www-form-urlencoded"); err != nil {
					failed = append(failed, fmt.Sprintf("recipient %d: %v", i+1, err))
				}
			}
			if len(failed) > 0 {
				return errors.New(strings.Join(failed, "; "))
			}
			return nil
		}})

	// Email APIs.
	RegisterKind(&Kind{Name: "sendgrid", Label: "SendGrid", Group: "email", Docs: "https://www.twilio.com/docs/sendgrid/api-reference/mail-send/mail-send",
		Fields:   append([]KindField{{Key: "apiKey", Label: "API key", Type: "secret", Required: true, Hint: "A SendGrid API key with Mail Send access"}}, opsEmailFields...),
		Validate: opsValidateEmail,
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			from, to, err := opsEmailParties(f)
			if err != nil {
				return err
			}
			recipients := []map[string]string{}
			for _, a := range to {
				recipients = append(recipients, map[string]string{"email": a})
			}
			sender := map[string]string{"email": from.Address}
			if from.Name != "" {
				sender["name"] = from.Name
			}
			return postJSON(ctx, m, sendGridAPI+"/v3/mail/send", map[string]string{"Authorization": "Bearer " + f["apiKey"]}, map[string]any{
				"personalizations": []any{map[string]any{"to": recipients}}, "from": sender, "subject": opsCut(n.title(), 900),
				"content": []any{map[string]string{"type": "text/plain", "value": n.body()}}})
		}})

	RegisterKind(&Kind{Name: "resend", Label: "Resend", Group: "email", Docs: "https://resend.com/docs/api-reference/emails/send-email",
		Fields:   append([]KindField{{Key: "apiKey", Label: "API key", Type: "secret", Required: true}}, opsEmailFields...),
		Validate: opsValidateEmail,
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			from, to, err := opsEmailParties(f)
			if err != nil {
				return err
			}
			return postJSON(ctx, m, resendAPI+"/emails", map[string]string{"Authorization": "Bearer " + f["apiKey"]}, map[string]any{
				"from": from.String(), "to": to, "subject": opsCut(n.title(), 900), "text": n.body()})
		}})

	RegisterKind(&Kind{Name: "brevo", Label: "Brevo", Group: "email", Docs: "https://developers.brevo.com/reference/sendtransacemail",
		Fields: []KindField{
			{Key: "apiKey", Label: "API key", Type: "secret", Required: true},
			{Key: "from", Label: "Sender email", Type: "text", Required: true, Hint: "A sender verified in Brevo"},
			{Key: "fromName", Label: "Sender name", Type: "text", Default: "WeManageIt"},
			{Key: "to", Label: "To", Type: "text", Required: true, Hint: "Separate several addresses with commas"},
		},
		Validate: opsValidateEmail,
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			from, to, err := opsEmailParties(f)
			if err != nil {
				return err
			}
			recipients := []map[string]string{}
			for _, a := range to {
				recipients = append(recipients, map[string]string{"email": a})
			}
			name := f["fromName"]
			if name == "" {
				name = from.Name
			}
			sender := map[string]string{"email": from.Address}
			if name != "" {
				sender["name"] = name
			}
			return postJSON(ctx, m, brevoAPI+"/v3/smtp/email", map[string]string{"api-key": f["apiKey"], "Accept": "application/json"}, map[string]any{
				"sender": sender, "to": recipients, "subject": opsCut(n.title(), 900), "textContent": n.body()})
		}})
}

// opsgenieSend opens or closes an Opsgenie (or Jira Service Management
// Operations) alert, using the alias as the key.
func opsgenieSend(ctx context.Context, m *Module, base string, f map[string]string, n Notification) error {
	headers := map[string]string{"Authorization": "GenieKey " + f["apiKey"]}
	alias := opsKey(n)
	if n.Event == "resolve" {
		return postJSON(ctx, m, base+"/v2/alerts/"+url.PathEscape(alias)+"/close?identifierType=alias", headers,
			map[string]any{"source": "WeManageIt", "user": "WeManageIt", "note": opsCut(n.body(), 25000)})
	}
	priority := f[n.Alert.Level+"Priority"]
	if priority == "" {
		priority = map[string]string{"critical": "P1", "warning": "P3"}[n.Alert.Level]
	}
	if priority == "" || n.Event == "test" {
		priority = "P5"
	}
	tags := []string{"WeManageIt"}
	if n.Alert.Type != "" {
		tags = append(tags, n.Alert.Type)
	}
	details := map[string]string{}
	for k, v := range opsDetails(n) {
		details[opsCut(k, 50)] = opsCut(v, 500)
	}
	return postJSON(ctx, m, base+"/v2/alerts", headers, map[string]any{"message": opsCut(n.title(), 130), "alias": alias, "description": opsCut(n.body(), 15000),
		"priority": priority, "source": "WeManageIt", "entity": opsCut(opsSource(n), 512), "tags": tags, "details": details})
}

var opsEmailFields = []KindField{
	{Key: "from", Label: "From", Type: "text", Required: true, Placeholder: "WeManageIt <alerts@example.com>", Hint: "An address on a domain verified with the provider"},
	{Key: "to", Label: "To", Type: "text", Required: true, Hint: "Separate several addresses with commas"},
}

func opsEmailParties(f map[string]string) (*mail.Address, []string, error) {
	from, err := opsSender(f["from"], "From")
	if err != nil {
		return nil, nil, err
	}
	to, err := opsEmails(f["to"], "To", 50)
	return from, to, err
}

func opsValidateEmail(f map[string]string) error {
	_, _, err := opsEmailParties(f)
	return err
}

func opsTwilioTo(list string) ([]string, error) {
	out := []string{}
	for _, s := range opsList(list) {
		p, err := opsPhone(s)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, errors.New("Twilio needs a phone number to send to")
	}
	if len(out) > 10 {
		return nil, errors.New("Twilio sends to at most 10 numbers")
	}
	return out, nil
}
