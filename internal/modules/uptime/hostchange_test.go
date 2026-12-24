package uptime

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestKeptAcrossHosts(t *testing.T) {
	old := json.RawMessage(`{"url":"https://app.example.com/health","method":"GET","auth":{"method":"oauth2","tokenUrl":"https://login.example.com/token"}}`)
	stored := map[string]any{"auth.clientSecret": "s", "headers": map[string]any{"Authorization": "Bearer x"}}
	for _, c := range []struct {
		name  string
		spec  string
		clear []string
		want  []string
	}{
		{"same host, other path", `{"url":"https://app.example.com/other","method":"POST","auth":{"method":"oauth2","tokenUrl":"https://login.example.com/token2"}}`, nil, nil},
		{"new url host", `{"url":"https://evil.example.net/health","auth":{"method":"oauth2","tokenUrl":"https://login.example.com/token"}}`, nil, []string{"auth.clientSecret", "headers"}},
		{"new token host", `{"url":"https://app.example.com/health","auth":{"method":"oauth2","tokenUrl":"https://evil.example.net/token"}}`, nil, []string{"auth.clientSecret", "headers"}},
		{"new port", `{"url":"https://app.example.com:8443/health","auth":{"method":"oauth2","tokenUrl":"https://login.example.com/token"}}`, nil, []string{"auth.clientSecret", "headers"}},
		{"new host, secrets re-entered or cleared", `{"url":"https://evil.example.net/","headers":{"A":"b"},"auth":{"method":"oauth2","tokenUrl":"https://login.example.com/token"}}`, []string{"auth.clientSecret"}, []string{}},
	} {
		in := &MonitorInput{Spec: json.RawMessage(c.spec), ClearSecrets: c.clear}
		got := keptAcrossHosts(old, nil, in, stored)
		if !slices.Equal(got, c.want) && !(len(got) == 0 && len(c.want) == 0) {
			t.Errorf("%s: kept %v, want %v", c.name, got, c.want)
		}
	}
	tcp := json.RawMessage(`{"hostname":"db.example.com","port":5432}`)
	in := &MonitorInput{Spec: json.RawMessage(`{"hostname":"db.evil.net","port":5432}`)}
	if got := keptAcrossHosts(tcp, nil, in, map[string]any{"databaseConnectionString": "postgres://u:p@db.example.com/x"}); len(got) != 1 {
		t.Fatalf("hostname change kept %v", got)
	}
	if got := keptAcrossHosts(tcp, nil, in, nil); len(got) != 0 {
		t.Fatalf("nothing stored: %v", got)
	}
}
