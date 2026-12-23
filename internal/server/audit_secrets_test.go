package server

import (
	"encoding/json"
	"strings"
	"testing"

	apimodule "wemanageit/internal/modules/api"
	"wemanageit/internal/platform"
)

// Every operation that declares write-only fields exists in the catalog,
// so the audit trail finds the declaration by the request's route.
func TestAuditSecretRoutesExist(t *testing.T) {
	routes := map[string]bool{}
	for _, op := range apimodule.AuthOperations() {
		routes[op.Method+" "+op.Path] = true
	}
	for route := range platform.AuditSecretRoutes() {
		if !routes[route] {
			t.Errorf("%s declares audit secrets but is not in the API catalog", route)
		}
	}
}

// Alerter, contact method, monitor, backup repository and policy, registry, plugin
// connection and Uptime Kuma import secrets never reach the details the
// audit trail stores for a request (the recorder stores RedactRoute of the
// body). Every secret below contains SECRET; nothing else does.
func TestAuditSecretsNeverReachTheTrail(t *testing.T) {
	kuma := `{"version":"1.23","notificationList":[{"config":"{\"discordWebhookUrl\":\"https://discord.com/api/webhooks/SECRET-k1\"}"}],"monitorList":[{"name":"db","databaseConnectionString":"postgres://u:SECRET-k2@db/x"}]}`
	quoted, _ := json.Marshal(kuma)
	for route, body := range map[string]string{
		"POST /api/alerters":               `{"name":"ops","kind":"slack","destination":{"url":"https://hooks.slack.com/services/T0/B0/SECRET-a1","channel":"#ops"}}`,
		"PUT /api/alerters/{id}":           `{"name":"ops","kind":"webhook","destination":{"url":"https://example.com/hook?key=SECRET-a2","secret":"SECRET-a3","headers":{"X-API-Key":"SECRET-a4"}}}`,
		"POST /api/alerters#apprise":       `{"name":"ops","kind":"apprise","destination":{"targets":"discord://SECRET-a5@1234"}}`,
		"POST /api/alerters#apprise-tag":   `{"name":"ops","kind":"apprise","destination":{"url":"http://wmi:SECRET-a8@apprise:8000/notify/alerts","tag":"oncall"}}`,
		"POST /api/me/contact-methods":     `{"kind":"apprise","label":"Matrix","fields":{"url":"http://wmi:SECRET-cm1@apprise:8000/notify","targets":"matrix://ada:SECRET-cm2@matrix.example/!room"}}`,
		"PUT /api/me/contact-methods/{id}": `{"kind":"apprise","label":"Signal","version":2,"fields":{"url":"https://apprise.example/notify/SECRET-cm3","tag":"SECRET-cm4"}}`,
		"POST /api/me/contact-methods#sms": `{"kind":"sms","label":"Phone","fields":{"number":"+44770090SECRET"}}`,
		"POST /api/alerters#pagerduty":     `{"name":"ops","kind":"pagerduty","destination":{"fields":{"routingKey":"SECRET-a6","integrationUrl":"https://events.example/SECRET-a7","region":"us"}}}`,
		"POST /api/uptime/monitors":        `{"name":"api","type":"http","spec":{"url":"https://example.com","body":"{\"user\":\"SECRET-m1\"}","headers":{"Authorization":"SECRET-m2","X-API-Key":"SECRET-m3"}}}`,
		"PUT /api/uptime/monitors/{id}": `{"name":"db","type":"postgres","spec":{"databaseConnectionString":"postgres://u:SECRET-m4@db/x","snmp":{"community":"SECRET-m5","authKey":"SECRET-m6","privKey":"SECRET-m7"},
			"grpc":{"metadata":{"x-token":"SECRET-m8"},"body":"SECRET-m9"},"auth":{"tlsKey":"SECRET-m10"},"remoteBrowser":"ws://SECRET-m11"}}`,
		"POST /api/uptime/journeys/test":    `{"type":"journey","spec":{"journey":{"steps":[{"name":"a","url":"https://example.com"}],"secrets":{"PASSWORD":"SECRET-j1"}}}}`,
		"POST /api/uptime/monitors#journey": `{"name":"shop","type":"browser-journey","spec":{"remoteBrowser":"ws://SECRET-j2","journey":{"steps":[],"secrets":{"PASSWORD":"SECRET-j3"}}}}`,
		// A review takes the body of what it reviews.
		"POST /api/environments/{id}/containers/review":                     `{"name":"db","env":["POSTGRES_PASSWORD=SECRET-w11"],"command":["--password=SECRET-w12"],"args":["SECRET-w13"]}`,
		"POST /api/environments/{id}/containers/{container}/replace/review": `{"name":"db","env":["POSTGRES_PASSWORD=SECRET-w14"]}`,
		"POST /api/uptime/monitors/review":                                  `{"name":"db","type":"postgres","spec":{"databaseConnectionString":"postgres://u:SECRET-w1@db/x","body":"SECRET-w2","headers":{"Authorization":"SECRET-w3"},"grpc":{"metadata":{"x-token":"SECRET-w4"},"body":"SECRET-w5"}}}`,
		"POST /api/backup-policies/review":                                  `{"name":"nightly","env":{"AWS_ACCESS_KEY_ID":"SECRET-w6"}}`,
		"POST /api/kubernetes/cloud/review":                                 `{"name":"gke","auth":{"provider":"gke","project":"p","serviceAccountJson":"{\"private_key\":\"SECRET-w7\"}"}}`,
		"POST /api/environments/review":                                     `{"name":"eks","kind":"kubernetes","tls":{"cloud":{"provider":"eks","accessKeyId":"AKIA","secretAccessKey":"SECRET-w8"},"token":"SECRET-w9"}}`,
		"POST /api/kubeconfig/review":                                       `{"name":"k","kubeconfig":"SECRET-w10"}`,
		"POST /api/uptime/imports":                                          `{"source":"file","file":` + string(quoted) + `}`,
		"POST /api/backup-repositories":                                     `{"name":"b2","kind":"b2","password":"SECRET-r1","env":{"B2_ACCOUNT_ID":"SECRET-r2","B2_ACCOUNT_KEY":"SECRET-r3"}}`,
		"PUT /api/backup-repositories/{id}":                                 `{"name":"drive","kind":"rclone","env":{"client_secret":"SECRET-r4","token":"SECRET-r5","sas_url":"SECRET-r6"}}`,
		"PUT /api/backup-policies/{id}":                                     `{"name":"nightly","env":{"AWS_ACCESS_KEY_ID":"SECRET-p1"}}`,
		"PUT /api/backup-policies/{id}/healthcheck":                         `{"url":"https://hc-ping.com/SECRET-p2"}`,
		"POST /api/registries":                                              `{"name":"ghcr","username":"ada","secret":"SECRET-g1"}`,
		"PUT /api/plugins/{id}/connection":                                  `{"values":{"endpoint":"https://x","apiPassphrase":"SECRET-c1","account":"SECRET-c2"}}`,
		"PUT /api/vulnerabilities/policy":                                   `{"ai":{"provider":"anthropic","apiKey":"SECRET-v1"}}`,
		// Audit 2026-11 M-3.
		"POST /api/kubernetes/cloud":            `{"name":"gke","auth":{"provider":"gke","project":"p","serviceAccountJson":"{\"private_key\":\"SECRET-k1\"}"}}`,
		"PUT /api/environments/{id}":            `{"name":"gke","kind":"kubernetes","tls":{"cloud":{"provider":"gke","serviceAccountJson":"SECRET-e1"},"token":"SECRET-e2"}}`,
		"POST /api/environments":                `{"name":"eks","kind":"kubernetes","tls":{"cloud":{"provider":"eks","accessKeyId":"AKIA","secretAccessKey":"SECRET-e3"}}}`,
		"POST /api/connection-resources":        `{"workspaceId":"w","name":"blob","type":"azure_blob","value":{"accountName":"acct","accountKey":"SECRET-cr1","container":"c"}}`,
		"PUT /api/connection-resources/{id}":    `{"workspaceId":"w","name":"gcs","type":"gcs","value":{"bucket":"b","serviceAccountKey":"SECRET-cr2"}}`,
		"POST /api/connection-resources#custom": `{"workspaceId":"w","name":"crm","type":"crm_api","value":{"endpoint":"https://crm","pin":"SECRET-cr3"}}`,
		"POST /api/incident-providers":          `{"name":"sms","kind":"bearsms","destination":{"fields":{"hashKey":"SECRET-ip1","sender":"ops"}}}`,
		"PUT /api/incident-providers/{id}":      `{"name":"sms","kind":"ooredoo","destination":{"fields":{"accessKey":"SECRET-ip2"}}}`,
	} {
		var in any
		if err := json.Unmarshal([]byte(body), &in); err != nil {
			t.Fatalf("%s: %v", route, err)
		}
		route, _, _ = strings.Cut(route, "#")
		out, _ := json.Marshal(platform.Redact(map[string]any{"route": route, "body": platform.RedactRoute(route, in)}))
		if strings.Contains(string(out), "SECRET") {
			t.Errorf("%s: %s", route, out)
		}
		if !strings.Contains(string(out), `"body":{`) {
			t.Errorf("%s: the body was not kept: %s", route, out)
		}
	}
	// A built-in type's other fields stay readable.
	var in any
	json.Unmarshal([]byte(`{"type":"azure_blob","value":{"accountName":"acct","accountKey":"k"}}`), &in)
	if out, _ := json.Marshal(platform.RedactRoute("POST /api/connection-resources", in)); !strings.Contains(string(out), `"acct"`) {
		t.Errorf("the account name was redacted: %s", out)
	}
}
