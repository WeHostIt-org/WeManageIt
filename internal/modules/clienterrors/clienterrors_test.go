package clienterrors

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestClientErrors logs a report as one warn line with the person and
// request ID, cut and cleaned, answers 204, and refuses oversized bodies,
// invalid JSON, API keys and floods.
func TestClientErrors(t *testing.T) {
	var buf bytes.Buffer
	c := New()
	c.Logger = slog.New(platform.NewLogHandler(platform.LogOptions{Level: slog.LevelInfo}, &buf))
	now := time.Unix(1_700_000_000, 0)
	c.now = func() time.Time { return now }
	mux := http.NewServeMux()
	c.Register(mux)
	user := platform.User{ID: "user-1", Username: "ada", Role: "viewer"}
	send := func(u platform.User, body string, header ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/client-errors", strings.NewReader(body))
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		ctx := platform.WithRequestID(req.Context(), "req-12345678")
		if u.ID != "" {
			ctx = platform.WithUser(ctx, u)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req.WithContext(ctx))
		return rec
	}

	report, _ := json.Marshal(ClientError{
		Message:        "TypeError: x is undefined\nlevel=ERROR msg=forged",
		Stack:          "at a (app.js:1)\n" + strings.Repeat("at b (app.js:2)\n", 600),
		ComponentStack: "\n    in Page\n    in App",
		URL:            "https://wmi.example/settings?token=secret-token#frag",
		UserAgent:      "Mozilla/5.0\r\nX-Injected: 1",
		AppVersion:     "1.2.3",
	})
	if rec := send(user, string(report)); rec.Code != 204 || rec.Body.Len() != 0 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	out := buf.String()
	if strings.Count(out, "\n") != 1 {
		t.Fatalf("want one log line, got %q", out)
	}
	for _, want := range []string{"level=WARN", `msg="Client error"`, "user_id=user-1", "request_id=req-12345678",
		`message="TypeError: x is undefined | level=ERROR msg=forged"`, `url=https://wmi.example/settings `, `user_agent="Mozilla/5.0 | X-Injected: 1"`, "app_version=1.2.3"} {
		if !strings.Contains(out, want) {
			t.Errorf("log line lacks %q: %s", want, out)
		}
	}
	if strings.Contains(out, "secret-token") || strings.Contains(out, "frag") {
		t.Error("the page address kept its query or fragment")
	}
	// The stack is cut to its limit.
	if i := strings.Index(out, "stack="); i < 0 || len(out) > clientErrorLimits.stack+2000 {
		t.Errorf("stack not cut: %d bytes", len(out))
	}

	buf.Reset()
	// Unknown fields are ignored; missing ones are empty.
	if rec := send(user, `{"message":"only this","extra":1}`); rec.Code != 204 {
		t.Errorf("partial report: %d", rec.Code)
	}
	if rec := send(user, `{"message": 5}`); rec.Code != 400 {
		t.Errorf("non-string field: %d", rec.Code)
	}
	if rec := send(user, "not json"); rec.Code != 400 {
		t.Errorf("invalid JSON: %d", rec.Code)
	}
	if rec := send(user, `{"stack":"`+strings.Repeat("a", 17<<10)+`"}`); rec.Code != 413 {
		t.Errorf("oversized body: %d", rec.Code)
	}
	if rec := send(user, `{"message":"x"}`, "Authorization", "Bearer wmi_key"); rec.Code != 403 {
		t.Errorf("API key: %d", rec.Code)
	}
	if rec := send(platform.User{}, `{"message":"x"}`); rec.Code != 403 {
		t.Errorf("no user: %d", rec.Code)
	}

	// A burst, then one report every six seconds, per person.
	flood := platform.User{ID: "user-2"}
	for i := 0; i < clientErrorBurst; i++ {
		if rec := send(flood, `{"message":"x"}`); rec.Code != 204 {
			t.Fatalf("report %d: %d", i, rec.Code)
		}
	}
	if rec := send(flood, `{"message":"x"}`); rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Errorf("flood: %d", rec.Code)
	}
	if rec := send(user, `{"message":"x"}`); rec.Code != 204 {
		t.Errorf("another person is not limited: %d", rec.Code)
	}
	now = now.Add(7 * time.Second)
	if rec := send(flood, `{"message":"x"}`); rec.Code != 204 {
		t.Errorf("after six seconds: %d", rec.Code)
	}
}

func TestPageAddress(t *testing.T) {
	for in, want := range map[string]string{
		"https://a.example/x?y=1#z":       "https://a.example/x",
		"https://user:pass@a.example/p?q": "https://a.example/p",
		"/relative?token=1":               "/relative",
		"%zz":                             "",
	} {
		if got := pageAddress(in); got != want {
			t.Errorf("pageAddress(%q) = %q, want %q", in, got, want)
		}
	}
}
