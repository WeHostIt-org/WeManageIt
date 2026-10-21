package triggers

import (
	"net/http/httptest"
	"testing"
)

func TestEventKey(t *testing.T) {
	a := eventKey(map[string]any{"id": "e1", "topic": "/subscriptions/x/topics/a"})
	if a == "" || len(a) != 64 {
		t.Fatalf("key %q", a)
	}
	if b := eventKey(map[string]any{"id": "e1", "topic": "/subscriptions/x/topics/a", "data": map[string]any{"other": true}}); b != a {
		t.Fatal("same id and topic must give the same key")
	}
	if b := eventKey(map[string]any{"id": "e1", "topic": "/subscriptions/x/topics/b"}); b == a {
		t.Fatal("ids of different topics must not collide")
	}
	if b := eventKey(map[string]any{"id": "e1", "source": "/subscriptions/x/topics/a", "specversion": "1.0"}); b != a {
		t.Fatal("CloudEvents source should be treated like the Event Grid topic")
	}
	for _, ev := range []map[string]any{{}, {"id": ""}, {"id": "  "}, {"id": 5}} {
		if eventKey(ev) != "" {
			t.Fatalf("event without a string id deduplicated: %v", ev)
		}
	}
}

func TestPushTokenPrefersHeaders(t *testing.T) {
	r := httptest.NewRequest("POST", "/hooks/triggers/x?token=query", nil)
	if pushToken(r) != "query" {
		t.Fatal("query fallback")
	}
	r.Header.Set("X-WMI-Token", "header")
	if pushToken(r) != "header" {
		t.Fatal("X-WMI-Token should win over the query")
	}
	r.Header.Set("Authorization", "Bearer bearer")
	if pushToken(r) != "bearer" {
		t.Fatal("bearer should win")
	}
	if validToken("", "") || validToken("a", "") || validToken("", "a") || validToken("a", "b") || !validToken("a", "a") {
		t.Fatal("validToken")
	}
}
