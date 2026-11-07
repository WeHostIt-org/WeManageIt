package pluginkit

import (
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
