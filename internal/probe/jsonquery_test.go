//go:build !probe_lean

package probe

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestJSONQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/text" {
			io.WriteString(w, "plain ok")
			return
		}
		io.WriteString(w, `{"status":"ok","load":0.75,"healthy":true,"items":[{"name":"a","status":"up"},{"name":"b","status":"down"},{"name":"c","status":"up"}]}`)
	}))
	defer srv.Close()
	tests := []struct {
		path, query, op, want string
		up                    bool
		msg                   string
	}{
		{"/", "status", "", "ok", true, `query returned "ok", expected == "ok"`},
		{"/", "status", "!=", "ok", false, `query returned "ok", expected != "ok"`},
		{"/", `$count(items[status="up"])`, "==", "2", true, `query returned "2", expected == "2"`},
		{"/", `$count(items[status="up"])`, ">", "2", false, `query returned "2", expected > "2"`},
		{"/", "load", "<", "1", true, `query returned "0.75", expected < "1"`},
		{"/", "healthy", "==", "true", true, `query returned "true", expected == "true"`},
		{"/", "items[status='down'].name", "", "b", true, `query returned "b", expected == "b"`},
		{"/", "items.name", "contains", `"c"`, true, `query returned "[\"a\",\"b\",\"c\"]", expected contains "\"c\""`},
		{"/", "missing", "", "x", false, `query returned nothing, expected == "x"`},
		{"/", "items[", "", "x", false, "JSON query failed: "},
		{"/", "status", "<", "1", false, `query returned "ok": "ok" and "1" are not both numbers`},
		{"/text", "$", "starts_with", "plain", true, `query returned "plain ok", expected starts_with "plain"`},
	}
	for _, tt := range tests {
		r := httpRun(&Spec{Type: "json-query", URL: srv.URL + tt.path, JSONQuery: tt.query, JSONOperator: tt.op, ExpectedValue: tt.want, RetryOnlyOnStatusCodeFailure: true}, nil)
		if r.Up != tt.up || !strings.HasPrefix(r.Message, tt.msg) {
			t.Fatalf("%s %s %q: got up=%v %q, want up=%v %q", tt.query, tt.op, tt.want, r.Up, r.Message, tt.up, tt.msg)
		}
		if r.NoRetry == r.Up {
			t.Fatalf("%s: NoRetry=%v with up=%v", tt.query, r.NoRetry, r.Up)
		}
	}
}

func TestJSONataTimeout(t *testing.T) {
	start := time.Now()
	// An endless tail call: JSONata loops without growing the stack.
	_, _, err := evalJSONata(context.Background(), `($f := function($x){ $f($x + 1) }; $f(0))`, []byte(`{}`))
	if err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Fatalf("got %v, want a timeout", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %s, want about %s", d, jsonataTimeout)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start = time.Now()
	if _, _, err := evalJSONata(ctx, `($f := function($x){ $f($x + 1) }; $f(0))`, []byte(`{}`)); err == nil || time.Since(start) > 900*time.Millisecond {
		t.Fatalf("context deadline: got %v after %s", err, time.Since(start))
	}
}

// TestJSONataBudgetAfterLoad: loading JSONata into the VM does not count
// against the expression's second, so a slow load (a busy machine, the
// race detector) does not fail a quick expression; loading has its own
// bound.
func TestJSONataBudgetAfterLoad(t *testing.T) {
	old := jsonataLoading
	defer func() { jsonataLoading = old }()
	jsonataLoading = func() { time.Sleep(jsonataTimeout + 300*time.Millisecond) }
	if got, defined, err := evalJSONata(context.Background(), `$sum(n)`, []byte(`{"n":[1,2,3]}`)); err != nil || !defined || got != "6" {
		t.Fatalf("slow load: %q %v %v", got, defined, err)
	}
	oldLoad := jsonataLoadTimeout
	defer func() { jsonataLoadTimeout = oldLoad }()
	jsonataLoadTimeout = 200 * time.Millisecond
	jsonataLoading = func() { time.Sleep(400 * time.Millisecond) }
	if _, _, err := evalJSONata(context.Background(), `1`, []byte(`{}`)); err == nil || !strings.Contains(err.Error(), "did not load") {
		t.Fatalf("load bound: %v", err)
	}
	// The sleeping evaluation counted as stuck until it ends.
	for deadline := time.Now().Add(5 * time.Second); jsonataStuck.Load() > 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
	}
}

func TestJSONataConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	errs := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, defined, err := evalJSONata(context.Background(), `$sum(n)`, []byte(`{"n":[1,2,3]}`))
			if err != nil || !defined || got != "6" {
				errs <- got
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent evaluation returned %q", e)
	}
}
