package flows

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// runHTTP runs an HTTP Request node with the given private hosts allowed.
func runHTTP(t *testing.T, allow []string, params map[string]any, in ...Item) ([][]Item, *graphRun, error) {
	t.Helper()
	n := Node{ID: "node", Name: "Node", Type: "core.http", Parameters: params}
	g := &Graph{Nodes: []Node{n}}
	r := testGraphRun(t, g)
	r.m.testSettings = &Settings{PrivateHosts: allow}
	inputs := [][]Item{in}
	r.record(&g.Nodes[0], inputs)
	c := &NodeCall{r: r, Node: &g.Nodes[0], Path: "node", Inputs: inputs, All: in, creds: &nodeCreds{}}
	out, err := nodeTypes["core.http"].Run(context.Background(), c)
	return out, r, err
}

func TestHTTPRequestEgress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()
	params := map[string]any{"url": srv.URL}

	// Loopback is private: refused unless an administrator allowed it.
	if _, _, err := runHTTP(t, nil, params); err == nil || !strings.Contains(err.Error(), "private") {
		t.Fatalf("loopback without an allowed host: %v", err)
	}
	out, _, err := runHTTP(t, []string{"127.0.0.1"}, params)
	if err != nil || jsonString(jsonOf(out[0])) != `[{"ok":true}]` {
		t.Fatalf("allowed loopback: %v %v", out, err)
	}
	// Metadata addresses are refused even when allowed.
	_, _, err = runHTTP(t, []string{"169.254.169.254"}, map[string]any{"url": "http://169.254.169.254/latest/meta-data/", "timeout": 2.0})
	if err == nil || !strings.Contains(err.Error(), "metadata") {
		t.Fatalf("metadata: %v", err)
	}
	// Redirects to a private address are checked when dialed.
	redir := httptest.NewServer(http.RedirectHandler("http://169.254.169.254/", http.StatusFound))
	defer redir.Close()
	if _, _, err := runHTTP(t, []string{"127.0.0.1"}, map[string]any{"url": redir.URL, "timeout": 2.0}); err == nil || !strings.Contains(err.Error(), "metadata") {
		t.Fatalf("redirect to metadata: %v", err)
	}
	if p := checkProblems("core.http", map[string]any{"url": "file:///etc/passwd"}); !strings.Contains(p, "http or https") {
		t.Fatalf("file URL: %q", p)
	}
	if _, err := buildRequest(context.Background(), map[string]any{"url": "ftp://example.com/x"}, "ftp://example.com/x", nil); err != errScheme {
		t.Fatalf("ftp: %v", err)
	}
}

func TestHTTPRequestNode(t *testing.T) {
	var seen atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen.Store(map[string]string{"method": r.Method, "query": r.URL.RawQuery, "type": r.Header.Get("Content-Type"), "body": string(b), "token": r.Header.Get("X-Api-Token")})
		switch r.URL.Path {
		case "/list":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":{"items":[{"n":1},{"n":2},3]}}`)
		case "/text":
			_, _ = io.WriteString(w, "hello")
		case "/missing":
			w.WriteHeader(404)
			_, _ = io.WriteString(w, "no such thing")
		case "/image":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte{0x89, 'P', 'N', 'G'})
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"path": r.URL.Path})
		}
	}))
	defer srv.Close()
	allow := []string{"127.0.0.1"}
	last := func() map[string]string { return seen.Load().(map[string]string) }

	// Expressions per item; query and headers; JSON bodies.
	out, r, err := runHTTP(t, allow, map[string]any{
		"method": "POST", "url": srv.URL + "/orders/{{ $json.id }}", "bodyType": "json", "json": "{{ $json }}",
		"query":   []any{map[string]any{"name": "q", "value": "{{ $json.id * 2 }}"}},
		"headers": []any{map[string]any{"name": "X-Api-Token", "value": "tok-secret-123"}},
	}, Item{JSON: map[string]any{"id": 7.0}}, Item{JSON: map[string]any{"id": 8.0}})
	if err != nil {
		t.Fatal(err)
	}
	if got := jsonString(jsonOf(out[0])); got != `[{"path":"/orders/7"},{"path":"/orders/8"}]` {
		t.Fatalf("per item: %s", got)
	}
	if l := last(); l["method"] != "POST" || l["query"] != "q=16" || l["type"] != "application/json" || l["body"] != `{"id":8}` || l["token"] != "tok-secret-123" {
		t.Fatalf("request: %v", l)
	}
	if out[0][1].PairedItem[0].Item != 1 {
		t.Fatalf("pairing: %v", out[0][1].PairedItem)
	}
	if !strings.Contains(strings.Join(r.store.secrets, ","), "tok-secret-123") {
		t.Fatalf("a token header is not masked: %v", r.store.secrets)
	}

	// Form bodies.
	if _, _, err := runHTTP(t, allow, map[string]any{"method": "PUT", "url": srv.URL + "/f", "bodyType": "form",
		"bodyFields": []any{map[string]any{"name": "a", "value": "1 2"}}}); err != nil {
		t.Fatal(err)
	}
	if l := last(); l["type"] != "application/x-www-form-urlencoded" || l["body"] != "a=1+2" {
		t.Fatalf("form: %v", l)
	}

	// Split, full responses, text.
	out, _, _ = runHTTP(t, allow, map[string]any{"url": srv.URL + "/list", "split": "data.items"})
	if got := jsonString(jsonOf(out[0])); got != `[{"n":1},{"n":2},{"value":3}]` {
		t.Fatalf("split: %s", got)
	}
	out, _, _ = runHTTP(t, allow, map[string]any{"url": srv.URL + "/text", "fullResponse": true})
	if j := out[0][0].JSON; j["statusCode"] != 200 || j["body"] != "hello" {
		t.Fatalf("full: %v", j)
	}

	// Status errors, and neverError.
	if _, _, err := runHTTP(t, allow, map[string]any{"url": srv.URL + "/missing"}); err == nil || !strings.Contains(err.Error(), "404 Not Found: no such thing") {
		t.Fatalf("404: %v", err)
	}
	out, _, err = runHTTP(t, allow, map[string]any{"url": srv.URL + "/missing", "neverError": true, "fullResponse": true})
	if err != nil || out[0][0].JSON["statusCode"] != 404 {
		t.Fatalf("neverError: %v %v", out, err)
	}
	// Without the binary data store, file responses fail.
	if _, _, err := runHTTP(t, allow, map[string]any{"url": srv.URL + "/image"}); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("image: %v", err)
	}
	// Checks.
	for params, want := range map[*map[string]any]string{
		{"url": ""}: "give the URL",
		{"url": "https://x.test", "timeout": 900.0}:                        "timeout",
		{"url": "https://x.test", "method": "BREW"}:                        "unknown method",
		{"url": "https://x.test", "pagination": "nextUrl", "nextUrl": "x"}: "expression on $response",
		{"url": "https://x.test", "authentication": "credential"}:          "choose the Credential",
	} {
		if p := checkProblems("core.http", *params); !strings.Contains(p, want) {
			t.Errorf("check %v: %q, want %q", *params, p, want)
		}
	}
}

func TestHTTPRequestRetryAndPagination(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/flaky":
			if calls.Add(1) < 3 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(503)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/pages":
			p, _ := strconv.Atoi(r.URL.Query().Get("page"))
			if p > 3 {
				_, _ = io.WriteString(w, `[]`)
				return
			}
			_, _ = io.WriteString(w, `[{"page":`+strconv.Itoa(p)+`}]`)
		case "/cursor":
			c := r.URL.Query().Get("c")
			next := map[string]string{"": "/cursor?c=b", "c=b": "/cursor?c=c"}[r.URL.RawQuery]
			body, _ := json.Marshal(map[string]any{"c": c, "next": next})
			_, _ = w.Write(body)
		}
	}))
	defer srv.Close()
	allow := []string{"127.0.0.1"}

	out, _, err := runHTTP(t, allow, map[string]any{"url": srv.URL + "/flaky"})
	if err != nil || calls.Load() != 3 || len(out[0]) != 1 {
		t.Fatalf("retry: %v %v calls %d", out, err, calls.Load())
	}
	calls.Store(0)
	if _, _, err := runHTTP(t, allow, map[string]any{"url": srv.URL + "/flaky", "retryOnStatus": false}); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("no retry: %v", err)
	}

	out, _, err = runHTTP(t, allow, map[string]any{"url": srv.URL + "/pages", "pagination": "pageParameter", "maxPages": 10.0})
	if got := jsonString(jsonOf(out[0])); err != nil || got != `[{"page":1},{"page":2},{"page":3}]` {
		t.Fatalf("pages: %s %v", got, err)
	}
	out, _, _ = runHTTP(t, allow, map[string]any{"url": srv.URL + "/pages", "pagination": "pageParameter", "maxPages": 2.0})
	if len(out[0]) != 2 {
		t.Fatalf("max pages: %v", jsonOf(out[0]))
	}
	out, _, err = runHTTP(t, allow, map[string]any{"url": srv.URL + "/cursor", "pagination": "nextUrl", "nextUrl": "{{ $response.body.next }}"})
	if err != nil {
		t.Fatalf("cursor: %v", err)
	}
	if got := jsonString(jsonOf(out[0])); err != nil || !strings.Contains(got, `"c":"c"`) || len(out[0]) != 3 {
		t.Fatalf("cursor: %s %v", got, err)
	}
	out, _, err = runHTTP(t, allow, map[string]any{"url": srv.URL + "/cursor", "pagination": "nextUrl", "nextUrl": "{{ $response.body.next }}",
		"stopWhen": "expression", "stopExpression": "{{ $response.body.c === 'b' }}"})
	if err != nil || len(out[0]) != 2 {
		t.Log(err)
		t.Fatalf("stop expression: %v", jsonOf(out[0]))
	}
	if d := retryAfter("120", 1); d != maxRetryAfter {
		t.Fatalf("retry after cap: %s", d)
	}
}
