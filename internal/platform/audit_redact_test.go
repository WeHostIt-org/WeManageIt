package platform

import (
	"encoding/json"
	"strings"
	"testing"
)

// The key-name backstop catches write-only values whose names give them
// away, and addresses and header values by where they sit.
func TestRedactWidenedNames(t *testing.T) {
	in := map[string]any{}
	_ = json.Unmarshal([]byte(`{
	 "name":"ops","url":"https://example.com/status",
	 "destination":{"url":"https://hooks.slack.com/services/T0/B0/SECRET1","channel":"#ops","routingKey":"SECRET2","integrationKey":"SECRET3"},
	 "destinations":[{"targets":"discord://SECRET4@id","name":"d"}],
	 "headers":{"X-API-Key":"SECRET5","Accept":"SECRET6"},
	 "httpHeaders":[{"name":"X-Token-Id","value":"SECRET7"}],
	 "monitor":{"headers":"{\"Authorization\":\"SECRET8\"}","databaseConnectionString":"postgres://u:SECRET9@db/x","snmpCommunity":"SECRET10","community":"SECRET11",
	  "authKey":"SECRET12","privKey":"SECRET13","dsn":"SECRET14","api-key":"SECRET15","webhookUrl":"SECRET16"}
	}`), &in)
	out, _ := json.Marshal(Redact(in))
	if strings.Contains(string(out), "SECRET") {
		t.Errorf("a secret was kept: %s", out)
	}
	// What is not secret stays readable.
	for _, keep := range []string{`"name":"ops"`, `"url":"https://example.com/status"`, `"channel":"#ops"`, `"name":"X-Token-Id"`, `"name":"d"`} {
		if !strings.Contains(string(out), keep) {
			t.Errorf("%s lost: %s", keep, out)
		}
	}
}

func TestRedactRoute(t *testing.T) {
	AuditSecrets("POST /api/test-redact/{id}", "body", "monitors.*.extra", "env.*", "file")
	AuditSecrets("POST /api/test-redact/{id}", "list.*")
	var in any
	_ = json.Unmarshal([]byte(`{"name":"m","body":"user=SECRET1","monitors":[{"extra":"SECRET2","name":"a"},{"name":"b","extra":""}],
	 "env":{"B2_ACCOUNT_ID":"SECRET3","B2_ACCOUNT_KEY":"SECRET4"},"file":{"monitorList":[{"password":"SECRET5"}]},"list":["SECRET6"]}`), &in)
	out, _ := json.Marshal(RedactRoute("POST /api/test-redact/{id}", in))
	if strings.Contains(string(out), "SECRET") {
		t.Fatalf("%s", out)
	}
	if !strings.Contains(string(out), `"name":"m"`) || !strings.Contains(string(out), `"extra":""`) || !strings.Contains(string(out), `"file":"[redacted]"`) {
		t.Fatalf("%s", out)
	}
	// The input is not changed, and other routes only get the name rules.
	if b, _ := json.Marshal(in); !strings.Contains(string(b), "SECRET1") {
		t.Fatal("input changed")
	}
	if b, _ := json.Marshal(RedactRoute("POST /api/other", in)); !strings.Contains(string(b), "SECRET1") {
		t.Fatalf("%s", b)
	}
	if got := AuditSecretRoutes()["POST /api/test-redact/{id}"]; len(got) != 5 {
		t.Fatalf("%v", got)
	}
}
