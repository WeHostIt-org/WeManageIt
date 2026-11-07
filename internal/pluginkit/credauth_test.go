package pluginkit

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// credWith replaces the example plugin's credential type's fields, hosts
// and auth.
func credWith(fields []any, hosts []any, auth []any) func(map[string]any) {
	return func(m map[string]any) {
		c := m["credentials"].([]any)[0].(map[string]any)
		if fields != nil {
			c["fields"] = fields
		}
		if hosts != nil {
			c["hosts"] = hosts
		}
		c["auth"] = auth
	}
}

func secretField(id string) map[string]any {
	return map[string]any{"id": id, "label": id, "type": "secret", "required": true}
}

func textField(id string) map[string]any {
	return map[string]any{"id": id, "label": id, "type": "text"}
}

// credProblems are the example plugin's problems after change.
func credProblems(t *testing.T, change func(map[string]any)) string {
	t.Helper()
	return strings.Join(parse7(t, change).Problems(nodesFiles), "; ")
}

func TestCredentialQueryUnderscores(t *testing.T) {
	ok := credWith(nil, nil, []any{map[string]any{"type": "query", "name": "auth_token", "value": "{key}"}})
	if p := credProblems(t, ok); p != "" {
		t.Fatalf("auth_token: %s", p)
	}
	bad := credWith(nil, nil, []any{map[string]any{"type": "query", "name": "a token", "value": "{key}"}})
	if p := credProblems(t, bad); !strings.Contains(p, "parameter name of letters, digits, hyphens and underscores") {
		t.Fatalf("a space: %s", p)
	}
	hdr := credWith(nil, nil, []any{map[string]any{"type": "header", "name": "X_Key", "value": "{key}"}})
	if p := credProblems(t, hdr); !strings.Contains(p, "header name of letters, digits and hyphens") {
		t.Fatalf("headers keep their pattern: %s", p)
	}
}

func TestConnectionAuthQueryUnderscores(t *testing.T) {
	m := parse6(t, func(m map[string]any) {
		m["connection"].(map[string]any)["auth"] = []any{map[string]any{"host": "{url}", "type": "query", "name": "api_key", "value": "{token}"}}
	})
	if p := m.Problems(map[string]bool{"main.ts": true}); len(p) != 0 {
		t.Fatalf("api_key: %v", p)
	}
}

func TestCredentialBasicEmptyUsername(t *testing.T) {
	ok := credWith(nil, nil, []any{map[string]any{"type": "basic", "password": "{key}"}})
	if p := credProblems(t, ok); p != "" {
		t.Fatalf("empty username: %s", p)
	}
	bad := credWith(nil, nil, []any{map[string]any{"type": "basic", "username": "{nope}", "password": "{key}"}})
	if p := credProblems(t, bad); !strings.Contains(p, "is not a field of the credential") {
		t.Fatalf("a username still names fields: %s", p)
	}
}

func TestCredentialBodyField(t *testing.T) {
	if p := credProblems(t, credWith(nil, nil, []any{map[string]any{"type": "body", "name": "api_key", "value": "{key}"}})); p != "" {
		t.Fatalf("body: %s", p)
	}
	if p := credProblems(t, credWith([]any{secretField("key"), textField("list")}, nil,
		[]any{map[string]any{"type": "body", "name": "api_key", "value": "{list}"}})); !strings.Contains(p, "must be a secret field") {
		t.Fatalf("a body value is a secret: %s", p)
	}
}

func TestApplyCredentialBody(t *testing.T) {
	auth := []Auth{{Type: "body", Name: "api_key", Value: "{key}"}}
	values := map[string]string{"key": "s3cret"}
	send := func(method, contentType, body string) (*http.Request, error) {
		req, _ := http.NewRequest(method, "https://sendy.example.com/api/subscribers/active-subscriber-count.php", strings.NewReader(body))
		if body == "" {
			req.Body = http.NoBody
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		return req, ApplyCredential(req, auth, values, Held{})
	}
	read := func(req *http.Request) string {
		b, _ := ReadBody(req)
		if req.ContentLength != int64(len(b)) {
			t.Fatalf("content length %d for %d bytes", req.ContentLength, len(b))
		}
		return string(b)
	}
	req, err := send("POST", "application/x-www-form-urlencoded", "list_id=abc")
	if err != nil || read(req) != "api_key=s3cret&list_id=abc" {
		t.Fatalf("form: %v", err)
	}
	if again, _ := req.GetBody(); again != nil {
		b, _ := io.ReadAll(again)
		if string(b) != "api_key=s3cret&list_id=abc" {
			t.Fatalf("a retry sends the same body: %s", b)
		}
	}
	req, err = send("POST", "application/json", `{"list":"abc","n":12345678901234567890}`)
	if err != nil || read(req) != `{"api_key":"s3cret","list":"abc","n":12345678901234567890}` {
		t.Fatalf("json: %v %s", err, read(req))
	}
	req, err = send("POST", "", "")
	if err != nil || read(req) != "api_key=s3cret" || req.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
		t.Fatalf("an empty body becomes a form: %v", err)
	}
	if _, err = send("GET", "", ""); err == nil || !strings.Contains(err.Error(), "has none") {
		t.Fatalf("GET: %v", err)
	}
	if _, err = send("POST", "application/json", `[1]`); err == nil {
		t.Fatal("a JSON array has no fields")
	}
	if _, err = send("POST", "multipart/form-data; boundary=x", "--x--"); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("multipart: %v", err)
	}
}
