package pluginkit

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCredentialTokenExchangeProblems(t *testing.T) {
	fields := []any{map[string]any{"id": "url", "label": "Address", "type": "url"}, textField("username"), secretField("password")}
	exchange := func(x map[string]any, extra map[string]any) func(map[string]any) {
		a := map[string]any{"type": "token-exchange", "exchange": x}
		for k, v := range extra {
			a[k] = v
		}
		return func(m map[string]any) {
			m["egress"] = []any{"{url}", "api.example.com"}
			credWith(fields, []any{"{url}", "api.example.com"}, []any{a})(m)
		}
	}
	taiga := map[string]any{"url": "{url}/api/v1/auth", "body": map[string]any{"type": "normal", "username": "{username}", "password": "{password}"}, "token": "auth_token"}
	if p := credProblems(t, exchange(taiga, nil)); p != "" {
		t.Fatalf("taiga: %s", p)
	}
	fileMaker := map[string]any{"url": "https://api.example.com/fmi/data/vLatest/databases/{username}/sessions", "username": "{username}", "password": "{password}",
		"token": "response.token", "ttl": "14m"}
	if p := credProblems(t, exchange(fileMaker, map[string]any{"prefix": "Bearer "})); p != "" {
		t.Fatalf("filemaker: %s", p)
	}
	for want, x := range map[string]map[string]any{
		"must be one of the credential's hosts":     {"url": "https://evil.example.net/auth", "token": "t"},
		"a fixed https address, or starts with":     {"url": "http://api.example.com/auth", "token": "t"},
		"which must be a url field among":           {"url": "{username}/auth", "token": "t"},
		"token is the path to the token":            {"url": "{url}/auth", "token": "$.token"},
		"ttl is a duration from 1m to 24h":          {"url": "{url}/auth", "token": "t", "ttl": "48h"},
		"Core sets Host, Cookie, Content-Type":      {"url": "{url}/auth", "token": "t", "headers": map[string]any{"Host": "x"}},
		"exchange password names \"username\"":      {"url": "{url}/auth", "token": "t", "password": "{username}"},
		"which is not a field of the credential":    {"url": "{url}/auth", "token": "t", "body": map[string]any{"a": "{nope}"}},
		"a fixed https address, or starts with a u": {"url": "https://{username}.example.com/auth", "token": "t"},
	} {
		if p := credProblems(t, exchange(x, nil)); !strings.Contains(p, want) {
			t.Errorf("%s: %s", want, p)
		}
	}
	if p := credProblems(t, exchange(taiga, map[string]any{"prefix": "Bearer\n"})); !strings.Contains(p, "prefix is up to 40 characters") {
		t.Errorf("prefix: %s", p)
	}
	if p := credProblems(t, exchange(taiga, map[string]any{"in": "cookie"})); !strings.Contains(p, "in is header or query") {
		t.Errorf("in: %s", p)
	}
	two := func(m map[string]any) {
		exchange(taiga, nil)(m)
		c := m["credentials"].([]any)[0].(map[string]any)
		c["auth"] = append(c["auth"].([]any), c["auth"].([]any)[0])
	}
	if p := credProblems(t, two); !strings.Contains(p, "one token-exchange entry") {
		t.Errorf("two exchanges: %s", p)
	}
	if p := credProblems(t, credWith(nil, nil, []any{map[string]any{"type": "header", "name": "X-Key", "value": "{key}", "prefix": "x"}})); !strings.Contains(p, "in and prefix say where") {
		t.Errorf("prefix on a header: %s", p)
	}
	conn := parse6(t, func(m map[string]any) {
		m["connection"].(map[string]any)["auth"] = []any{map[string]any{"host": "{url}", "type": "bearer", "token": "{token}", "exchange": map[string]any{"url": "x"}}}
	})
	if p := strings.Join(conn.Problems(map[string]bool{"main.ts": true}), "; "); !strings.Contains(p, "are for credential types") {
		t.Errorf("connection auth: %s", p)
	}
}

func TestTokenExchangeRequestAndAnswer(t *testing.T) {
	values := map[string]string{"url": "https://taiga.example.com", "username": "u", "password": "p@ss"}
	x := &TokenExchange{URL: "{url}/api/v1/auth", Body: map[string]string{"type": "normal", "username": "{username}", "password": "{password}"}, Token: "auth_token"}
	req, err := x.Request(context.Background(), values)
	if err != nil || req.Method != "POST" || req.URL.String() != "https://taiga.example.com/api/v1/auth" || req.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("request: %v %+v", err, req)
	}
	if b, _ := io.ReadAll(req.Body); string(b) != `{"password":"p@ss","type":"normal","username":"u"}` {
		t.Fatalf("body: %s", b)
	}
	form := &TokenExchange{URL: "{url}/users/login", BodyType: "form", Body: map[string]string{"username": "{username}", "password": "{password}"}, Token: "token"}
	req, _ = form.Request(context.Background(), values)
	if b, _ := io.ReadAll(req.Body); string(b) != "password=p%40ss&username=u" || req.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
		t.Fatalf("form body: %s", b)
	}
	basic := &TokenExchange{URL: "{url}/sessions", Username: "{username}", Password: "{password}", Token: "response.token"}
	req, _ = basic.Request(context.Background(), values)
	if u, p, ok := req.BasicAuth(); !ok || u != "u" || p != "p@ss" {
		t.Fatal("basic sign-in")
	}
	if b, _ := io.ReadAll(req.Body); string(b) != "{}" {
		t.Fatalf("an empty JSON body: %s", b)
	}

	token, ttl, err := basic.Answer(200, []byte(`{"response":{"token":"abc"},"messages":[{"code":"0"}]}`))
	if err != nil || token != "abc" || ttl != time.Hour {
		t.Fatalf("answer: %q %v %v", token, ttl, err)
	}
	expiring := &TokenExchange{Token: "data.0.access_token", ExpiresIn: "data.0.expires_in", TTL: "2h"}
	if token, ttl, _ = expiring.Answer(201, []byte(`{"data":[{"access_token":"t","expires_in":600}]}`)); token != "t" || ttl != 9*time.Minute {
		t.Fatalf("expires in: %q %v", token, ttl)
	}
	if _, _, err = basic.Answer(401, []byte(`{"detail":"bad password p@ss"}`)); err == nil || strings.Contains(err.Error(), "p@ss") || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("refused: %v", err)
	}
	if _, _, err = basic.Answer(200, []byte(`{"response":{}}`)); err == nil {
		t.Fatal("no token")
	}
}

func TestApplyCredentialExchangedToken(t *testing.T) {
	send := func(a Auth) *http.Request {
		req, _ := http.NewRequest("GET", "https://api.example.com/x", nil)
		if err := ApplyCredential(req, []Auth{a}, nil, Held{Token: "tok"}); err != nil {
			t.Fatal(err)
		}
		return req
	}
	if got := send(Auth{Type: "token-exchange"}).Header.Get("Authorization"); got != "Bearer tok" {
		t.Fatalf("default: %q", got)
	}
	none := ""
	if got := send(Auth{Type: "token-exchange", Name: "X-Auth-Token", Prefix: &none}).Header.Get("X-Auth-Token"); got != "tok" {
		t.Fatalf("header: %q", got)
	}
	token := "Token "
	if got := send(Auth{Type: "token-exchange", Prefix: &token}).Header.Get("Authorization"); got != "Token tok" {
		t.Fatalf("prefix: %q", got)
	}
	if got := send(Auth{Type: "token-exchange", In: "query", Name: "access_token"}).URL.Query().Get("access_token"); got != "tok" {
		t.Fatalf("query: %q", got)
	}
	req, _ := http.NewRequest("GET", "https://api.example.com/x", nil)
	if ApplyCredential(req, []Auth{{Type: "token-exchange"}}, nil, Held{}) == nil {
		t.Fatal("no token, no request")
	}
}
