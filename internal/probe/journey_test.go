package probe

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// journeyShop is a small shop: a sign-in page with a form token, a
// sign-in that sets a cookie, and an API behind both.
func journeyShop(t *testing.T) *httptest.Server {
	t.Helper()
	var flaky atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("session"); err == nil {
			http.Error(w, "cookies of another run", 500)
			return
		}
		fmt.Fprint(w, `<html><title>Shop</title><form><input name="csrf" value="tok&1"><p class="hint">Sign <b>in</b></p></form></html>`)
	})
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("csrf") != "tok&1" || r.FormValue("password") != "s3cr&t pw" {
			http.Error(w, "refused", 403)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "sess-77", Path: "/"})
		w.Header().Set("X-Token", "head-9")
		w.Write([]byte(`{"user":{"id":42,"roles":["buyer","admin"]},"next":"http://` + r.Host + `/cart?x=1"}`))
	})
	mux.HandleFunc("GET /cart", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("session"); err != nil || c.Value != "sess-77" || r.Header.Get("Authorization") != "Bearer head-9" {
			http.Error(w, "no", 401)
			return
		}
		w.Write([]byte("order #1234 for sess-77"))
	})
	mux.HandleFunc("GET /echo", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(r.URL.RawQuery)) })
	mux.HandleFunc("GET /flaky", func(w http.ResponseWriter, r *http.Request) {
		if flaky.Add(1) < 3 {
			w.WriteHeader(503)
		}
	})
	mux.HandleFunc("GET /slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(3 * time.Second):
		case <-r.Context().Done():
		}
	})
	mux.HandleFunc("GET /away", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, r.URL.Query().Get("to"), 302) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func runJourney(t *testing.T, s *Spec) Result {
	t.Helper()
	if err := Validate(s); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return Run(context.Background(), s, nil)
}

func TestJourney(t *testing.T) {
	srv := journeyShop(t)
	s := &Spec{Type: TypeJourney, Journey: &Journey{
		Secrets: map[string]string{"PASSWORD": "s3cr&t pw"},
		Steps: []JourneyStep{
			{Name: "Open the sign-in page", URL: srv.URL + "/login",
				Save:    []JourneySave{{Name: "CSRF", From: "css", Expr: "input[name=csrf]", Attribute: "value"}},
				Expects: []JourneyExpect{{From: "css", Expr: ".hint", Operator: "==", Value: "Sign in"}, {From: "status", Operator: "==", Value: "200"}}},
			{Name: "Sign in", Method: "POST", URL: srv.URL + "/login", BodyEncoding: "form", Body: "csrf={{CSRF}}&password={{PASSWORD}}",
				Save: []JourneySave{{Name: "TOKEN", From: "header", Expr: "X-Token"}, {Name: "NEXT", From: "json", Expr: "next"}, {Name: "SESSION", From: "cookie", Expr: "session"}},
				Expects: []JourneyExpect{{From: "json", Expr: "user.id", Operator: ">", Value: "41"}, {From: "json", Expr: "user.roles[1]", Operator: "==", Value: "admin"},
					{From: "json", Expr: "error", Operator: "missing"}, {From: "header", Expr: "X-Token", Operator: "exists"}}},
			{Name: "Open the cart", URL: "{{NEXT}}", Headers: map[string]string{"Authorization": "Bearer {{TOKEN}}"},
				Save:    []JourneySave{{Name: "ORDER", From: "regex", Expr: `order #(\d+)`}},
				Expects: []JourneyExpect{{From: "body", Operator: "contains", Value: "{{SESSION}}"}, {From: "duration", Operator: "<", Value: "5000"}, {From: "body", Operator: "matches", Value: `^order`}}},
			{Name: "Escapes values", URL: srv.URL + "/echo?o={{ORDER}}&p={{PASSWORD}}", Expects: []JourneyExpect{{From: "body", Operator: "==", Value: "o=1234&p=s3cr%26t%20pw"}}},
		}}}
	// Twice: the second run must not carry the first one's cookies.
	for range 2 {
		r := runJourney(t, s)
		if !r.Up || r.Message != "4 of 4 steps passed" {
			t.Fatalf("%v %q", r.Up, r.Message)
		}
		for i, st := range r.Journey.Steps {
			if st.State != "passed" || st.Status != 200 || st.Tries != 1 || i > 0 && st.StartMs < r.Journey.Steps[i-1].StartMs {
				t.Fatalf("step %d: %+v", i, st)
			}
		}
	}
}

func TestJourneyFailures(t *testing.T) {
	srv := journeyShop(t)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("reached a host that is not allowed") }))
	defer other.Close()
	login := JourneyStep{Name: "Sign in", Method: "POST", URL: srv.URL + "/login", BodyEncoding: "form", Body: "csrf=tok%261&password={{PASSWORD}}"}
	for name, tt := range map[string]struct {
		steps []JourneyStep
		want  string
	}{
		"wrong value is not repeated": {[]JourneyStep{{Name: "Page", URL: srv.URL + "/login", Expects: []JourneyExpect{{From: "css", Expr: "input", Attribute: "value", Operator: "==", Value: "x"}}}}, "step 1 (Page): the element input is not what the step expects"},
		"status":                      {[]JourneyStep{{Name: "Cart", URL: srv.URL + "/cart"}, login}, "step 1 (Cart): answered 401 Unauthorized"},
		"missing to save":             {[]JourneyStep{{Name: "Page", URL: srv.URL + "/login", Save: []JourneySave{{Name: "A", From: "cookie", Expr: "nope"}}}}, "the cookie nope, to save as A, is missing"},
		"not JSON":                    {[]JourneyStep{{Name: "Page", URL: srv.URL + "/login", Expects: []JourneyExpect{{From: "json", Expr: "a", Operator: "exists"}}}}, "the answer is not JSON"},
		"slow step":                   {[]JourneyStep{{Name: "Slow", URL: srv.URL + "/slow", TimeoutMs: 100}}, "step 1 (Slow): took too long"},
		"redirect elsewhere":          {[]JourneyStep{{Name: "Away", URL: srv.URL + "/away?to=" + url.QueryEscape(strings.Replace(other.URL, "127.0.0.1", "localhost", 1))}}, "not among the hosts"},
		"redirect to metadata":        {[]JourneyStep{{Name: "Away", URL: srv.URL + "/away?to=http://169.254.169.254/latest"}}, "not among the hosts"},
		"saved host":                  {[]JourneyStep{{Name: "Echo", URL: srv.URL + "/echo?" + strings.TrimPrefix(other.URL, "http://"), Save: []JourneySave{{Name: "HOST", From: "body", Expr: "x"}}}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s := &Spec{Type: TypeJourney, Journey: &Journey{Secrets: map[string]string{"PASSWORD": "s3cr&t pw"}, Steps: tt.steps}}
			if name == "saved host" {
				s.Journey.Steps[0].Save[0] = JourneySave{Name: "HOST", From: "regex", Expr: "(.*)"}
				s.Journey.Steps = append(s.Journey.Steps, JourneyStep{Name: "Go", URL: "http://{{HOST}}/"})
				tt.want = "not among the hosts"
			}
			r := runJourney(t, s)
			if r.Up || !strings.Contains(r.Message, tt.want) {
				t.Fatalf("%v %q, want %q", r.Up, r.Message, tt.want)
			}
			b, _ := json.Marshal(r)
			for _, secret := range []string{"tok&1", "s3cr"} {
				if strings.Contains(string(b), secret) {
					t.Fatalf("the result holds %q: %s", secret, b)
				}
			}
			if name == "status" && r.Journey.Steps[1].State != "skipped" {
				t.Fatalf("%+v", r.Journey.Steps)
			}
		})
	}

	// A step may try again, and metadata stays blocked even when listed.
	r := runJourney(t, &Spec{Type: TypeJourney, Journey: &Journey{Steps: []JourneyStep{{Name: "Flaky", URL: srv.URL + "/flaky", Retries: 3}}}})
	if !r.Up || r.Journey.Steps[0].Tries != 3 {
		t.Fatalf("%q %+v", r.Message, r.Journey)
	}
	r = runJourney(t, &Spec{Type: TypeJourney, Journey: &Journey{Steps: []JourneyStep{{Name: "Meta", URL: "http://169.254.169.254/latest"}}}})
	if r.Up || !strings.Contains(r.Message, "metadata") {
		t.Fatalf("%q", r.Message)
	}
	// A secret in an error is masked.
	r = runJourney(t, &Spec{Type: TypeJourney, Journey: &Journey{Hosts: []string{"*.invalid"}, Secrets: map[string]string{"NAME": "hidden-name"},
		Steps: []JourneyStep{{Name: "Lookup", URL: "http://{{NAME}}.invalid/"}}}})
	if r.Up || strings.Contains(r.Message, "hidden-name") {
		t.Fatalf("%q", r.Message)
	}
	// Headers for one host do not follow a redirect to another.
	var got string
	two := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Get("X-Api-Key") + "." }))
	defer two.Close()
	r = runJourney(t, &Spec{Type: TypeJourney, Journey: &Journey{Hosts: []string{"127.0.0.1"}, Secrets: map[string]string{"KEY": "key-123"},
		Steps: []JourneyStep{{Name: "Away", URL: srv.URL + "/away?to=" + url.QueryEscape(two.URL), Headers: map[string]string{"X-Api-Key": "{{KEY}}"}}}}})
	if !r.Up || got != "." {
		t.Fatalf("%q sent %q", r.Message, got)
	}
}

func TestJourneyValidate(t *testing.T) {
	step := func(st JourneyStep) *Journey {
		if st.Name == "" {
			st.Name = "Step"
		}
		return &Journey{Steps: []JourneyStep{st}}
	}
	for want, j := range map[string]*Journey{
		"Add a first step":          {},
		"name it":                   {Steps: []JourneyStep{{URL: "https://example.com"}}},
		"no earlier step saves it":  step(JourneyStep{URL: "https://example.com/{{NOPE}}"}),
		"header holds a credential": step(JourneyStep{URL: "https://example.com", Headers: map[string]string{"authorization": "Bearer abc"}}),
		"holds a password as text":  step(JourneyStep{URL: "https://example.com", Method: "POST", Body: `{"password": "abc"}`}),
		"holds a token as text":     step(JourneyStep{URL: "https://example.com?token=abc"}),
		"among the hosts":           {Hosts: []string{"example.org"}, Steps: []JourneyStep{{Name: "A", URL: "https://example.com"}}},
		"list the hosts":            {Secrets: map[string]string{"H": "example.com"}, Steps: []JourneyStep{{Name: "A", URL: "https://{{H}}/"}}},
		"is not a host":             {Hosts: []string{"https://example.org"}, Steps: []JourneyStep{{Name: "A", URL: "https://example.com"}}},
		"https://":                  step(JourneyStep{URL: "file://example.com/etc"}),
		"selector is not valid":     step(JourneyStep{URL: "https://example.com", Expects: []JourneyExpect{{From: "css", Expr: "a[", Operator: "exists"}}}),
		"JSON path":                 step(JourneyStep{URL: "https://example.com", Expects: []JourneyExpect{{From: "json", Expr: "a..b", Operator: "exists"}}}),
		"Compare with":              step(JourneyStep{URL: "https://example.com", Expects: []JourneyExpect{{From: "status", Operator: "~"}}}),
		"need a browser journey":    step(JourneyStep{URL: "https://example.com", Action: "click"}),
		"up to 30 steps":            {Steps: make([]JourneyStep, 31)},
		"Try a step again 0 to 3":   step(JourneyStep{URL: "https://example.com", Retries: 9}),
		"cannot name a secret":      {Secrets: map[string]string{"A": "x"}, Credentials: []JourneyCredential{{Name: "A", Credential: "c", Field: "f"}}, Steps: []JourneyStep{{Name: "A", URL: "https://example.com"}}},
	} {
		if err := Validate(&Spec{Type: TypeJourney, Journey: j}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", want, err)
		}
	}
	for want, st := range map[string]JourneyStep{
		"Choose what to do":       {Action: "run"},
		"Name the element":        {Action: "click"},
		"like a password field":   {Action: "fill", Selector: "#password", Value: "abc"},
		"Press Enter":             {Action: "press", Value: "F1"},
		"Say what the page":       {Action: "check"},
		"belong to HTTP journeys": {Action: "open", URL: "https://example.com", Method: "POST"},
	} {
		if err := Validate(&Spec{Type: TypeBrowserJourney, Journey: step(st)}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", want, err)
		}
	}
	for host, want := range map[string]bool{"example.com": true, "example.com:8443": true, "a.example.org": true, "example.org": false, "badexample.org": false, "example.net:81": true, "example.net": false, "[::1]:80": true} {
		if got := hostAllowed([]string{"example.com", "*.example.org", "example.net:81", "::1"}, host); got != want {
			t.Errorf("%s: %v", host, got)
		}
	}
}

// pageCDP is a browser with one page, whose answers a test writes.
type pageCDP struct {
	mu      sync.Mutex
	calls   []string
	fetched map[string]string // address → continue or fail
	// eval answers a function of the page by the arguments it was given.
	eval func(fn string, args []any) any
	// load are the addresses the page asks for when it opens.
	load []string
	sent []map[string]any
	// window is what the private window was made with.
	window map[string]any
	closed []any
}

func (f *pageCDP) called(method string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.calls, method)
}

func (f *pageCDP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	var wmu sync.Mutex
	send := func(v any) {
		b, _ := json.Marshal(v)
		wmu.Lock()
		defer wmu.Unlock()
		c.Write(r.Context(), websocket.MessageText, b)
	}
	event := func(session, method string, params any) {
		send(map[string]any{"sessionId": session, "method": method, "params": params})
	}
	waiting := map[string]string{}
	for {
		_, b, err := c.Read(r.Context())
		if err != nil {
			return
		}
		var m struct {
			ID        int64          `json:"id"`
			SessionID string         `json:"sessionId"`
			Method    string         `json:"method"`
			Params    map[string]any `json:"params"`
		}
		json.Unmarshal(b, &m)
		f.mu.Lock()
		f.calls = append(f.calls, m.Method)
		f.mu.Unlock()
		var result any = map[string]any{}
		after := func() {}
		switch m.Method {
		case "Target.createBrowserContext":
			result = map[string]any{"browserContextId": "C1"}
			f.mu.Lock()
			f.window = m.Params
			f.mu.Unlock()
		case "Target.closeTarget":
			f.mu.Lock()
			f.closed = append(f.closed, m.Params["targetId"])
			f.mu.Unlock()
		case "Target.createTarget":
			if m.Params["browserContextId"] != "C1" {
				continue
			}
			result = map[string]any{"targetId": "T1"}
		case "Target.attachToTarget":
			result = map[string]any{"sessionId": "S1"}
		case "Page.navigate":
			result = map[string]any{"frameId": "T1", "loaderId": "L1"}
			after = func() {
				event("S1", "Page.frameStartedLoading", map[string]any{"frameId": "T1"})
				for i, u := range append([]string{m.Params["url"].(string)}, f.load...) {
					id := fmt.Sprint("R", i)
					waiting[id] = u
					event("S1", "Network.requestWillBeSent", map[string]any{"requestId": id, "timestamp": 1.0, "type": "Script", "request": map[string]any{"method": "GET", "url": u}})
					event("S1", "Fetch.requestPaused", map[string]any{"requestId": id, "request": map[string]any{"url": u, "method": "GET"}})
				}
				for _, kind := range []string{"service_worker", "shared_worker", "iframe"} {
					send(map[string]any{"method": "Target.targetCreated", "params": map[string]any{"targetInfo": map[string]any{"targetId": kind, "type": kind, "browserContextId": "C1"}}})
				}
				send(map[string]any{"method": "Target.targetCreated", "params": map[string]any{"targetInfo": map[string]any{"targetId": "else", "type": "service_worker", "browserContextId": "C2"}}})
				event("S1", "Target.attachedToTarget", map[string]any{"sessionId": "W1", "targetInfo": map[string]any{"targetId": "TW", "type": "worker"}})
				event("S1", "Runtime.consoleAPICalled", map[string]any{"type": "error", "args": []any{map[string]any{"value": "bad login for hunter-22"}}})
				event("S1", "Runtime.consoleAPICalled", map[string]any{"type": "log", "args": []any{map[string]any{"value": "chatter"}}})
			}
		case "Fetch.continueRequest", "Fetch.failRequest", "Fetch.fulfillRequest":
			id := m.Params["requestId"].(string)
			f.mu.Lock()
			f.fetched[waiting[id]] = strings.TrimSuffix(strings.TrimPrefix(m.Method, "Fetch."), "Request")
			all := len(f.fetched) == len(waiting)
			f.mu.Unlock()
			after = func() {
				if m.Method == "Fetch.failRequest" {
					event("S1", "Network.loadingFailed", map[string]any{"requestId": id, "timestamp": 1.2, "errorText": "net::ERR_BLOCKED_BY_CLIENT"})
				} else {
					kind := map[bool]string{true: "Document", false: "Script"}[id == "R0"]
					event("S1", "Network.responseReceived", map[string]any{"requestId": id, "type": kind, "frameId": "T1", "response": map[string]any{"status": 200}})
					event("S1", "Network.loadingFinished", map[string]any{"requestId": id, "timestamp": 1.5, "encodedDataLength": 900})
				}
				if all {
					event("S1", "Page.frameStoppedLoading", map[string]any{"frameId": "T1"})
				}
			}
		case "Runtime.evaluate":
			expr := m.Params["expression"].(string)
			at := strings.LastIndex(expr, ")(...")
			var args []any
			json.Unmarshal([]byte(strings.TrimSuffix(expr[at+5:], ")")), &args)
			result = map[string]any{"result": map[string]any{"value": f.eval(expr[1:at], args)}}
		case "Page.captureScreenshot":
			result = map[string]any{"data": base64.StdEncoding.EncodeToString([]byte("jpeg"))}
		}
		send(map[string]any{"id": m.ID, "sessionId": m.SessionID, "result": result})
		after()
	}
}

func TestBrowserJourney(t *testing.T) {
	var mu sync.Mutex
	filled, masked := []any{}, []any{}
	tries := 0
	shop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }))
	defer shop.Close()
	f := &pageCDP{fetched: map[string]string{}, load: []string{shop.URL + "/app.js?key=abc", "http://tracker.example.net/t.js", "http://169.254.169.254/latest"},
		eval: func(fn string, args []any) any {
			mu.Lock()
			defer mu.Unlock()
			switch fn {
			case jsFill:
				filled = args
				return ""
			case jsClick:
				// The button shows only after a moment.
				if tries++; tries < 3 {
					return "wait"
				}
				return ""
			case jsRead:
				return "Hello"
			case jsMask:
				masked = args
				return true
			case jsPage:
				return map[string]any{"url": "http://127.0.0.1/", "title": "Shop"}
			}
			return "wait"
		}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	s := &Spec{Type: TypeBrowserJourney, RemoteBrowser: "ws" + strings.TrimPrefix(srv.URL, "http"), Journey: &Journey{
		Hosts: []string{"127.0.0.1", "169.254.169.254"}, Secrets: map[string]string{"PASSWORD": "hunter-22"}, Screenshot: true,
		Steps: []JourneyStep{
			{Name: "Open the shop", Action: "open", URL: shop.URL + "/", Expects: []JourneyExpect{{From: "title", Operator: "==", Value: "Shop"}}},
			{Name: "Password", Action: "fill", Selector: "#password", Value: "{{PASSWORD}}"},
			{Name: "Sign in", Action: "click", Selector: "button"},
			{Name: "Greeting", Action: "check", TimeoutMs: 500, Expects: []JourneyExpect{{From: "css", Expr: "h1", Operator: "==", Value: "Goodbye"}}},
			{Name: "Never", Action: "wait", Selector: "#x"},
		}}}
	r := runJourney(t, s)
	if r.Up || r.Message != "step 4 (Greeting): the element h1 is not what the step expects" || string(r.Screenshot) != "jpeg" {
		t.Fatalf("%v %q %q", r.Up, r.Message, r.Screenshot)
	}
	states := []string{}
	for _, st := range r.Journey.Steps {
		states = append(states, st.State)
	}
	if strings.Join(states, " ") != "passed passed passed failed skipped" {
		t.Fatal(states)
	}
	mu.Lock()
	seen := len(filled) == 3 && filled[1] == "hunter-22" && filled[2] == true && fmt.Sprint(masked) == "[[hunter-22] [#password]]"
	mu.Unlock()
	if !seen {
		t.Fatalf("filled %v, masked %v", filled, masked)
	}
	f.mu.Lock()
	want := map[string]string{shop.URL + "/": "fulfill", shop.URL + "/app.js?key=abc": "fulfill", "http://tracker.example.net/t.js": "fail", "http://169.254.169.254/latest": "fail"}
	if fmt.Sprint(f.fetched) != fmt.Sprint(want) {
		t.Fatalf("%v", f.fetched)
	}
	// The window has no way of its own to the network, and workers that
	// outlive the page are closed, but not another window's.
	if f.window["proxyServer"] != journeyNowhere || f.window["proxyBypassList"] != "<-loopback>" || !slices.Contains(f.closed, any("service_worker")) || !slices.Contains(f.closed, any("shared_worker")) || len(f.closed) != 2 {
		t.Errorf("window %v, closed %v", f.window, f.closed)
	}
	f.mu.Unlock()
	if !slices.Contains(r.Journey.Blocked, "tracker.example.net") || !slices.Contains(r.Journey.Blocked, "169.254.169.254") || len(r.Journey.Blocked) != 5 {
		t.Fatalf("%q", r.Journey.Blocked)
	}
	if fmt.Sprint(r.Journey.Console) != "[bad login for ***]" {
		t.Fatalf("%q", r.Journey.Console)
	}
	b, _ := json.Marshal(r)
	if len(r.Journey.Requests) != 4 || strings.Contains(string(b), "key=abc") || strings.Contains(string(b), "hunter-22") {
		t.Fatalf("%s", b)
	}
	if !f.called("Target.disposeBrowserContext") || f.called("Runtime.runIfWaitingForDebugger") {
		t.Fatal("the private window stayed, or the worker ran")
	}

	// Without the choice, no picture is taken.
	s.Journey.Screenshot, f.fetched = false, map[string]string{}
	if r := Run(context.Background(), s, nil); r.Screenshot != nil {
		t.Fatal("took a picture")
	}
	// The window is closed when the time is up too.
	s.TimeoutMs, s.Journey.Steps = 400, []JourneyStep{{Name: "Never", Action: "wait", Selector: "#x"}}
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
	if r := Run(context.Background(), s, nil); r.Up || !strings.Contains(r.Message, "timed out") || !f.called("Target.disposeBrowserContext") {
		t.Fatalf("%q", r.Message)
	}
}

// TestBrowserJourneyChromium runs a journey in a real browser:
// WMI_TEST_BROWSER is its DevTools address.
func TestBrowserJourneyChromium(t *testing.T) {
	remote := os.Getenv("WMI_TEST_BROWSER")
	if remote == "" {
		t.Skip("WMI_TEST_BROWSER is not set")
	}
	// A browser on this machine can use the proxy a local one gets, too.
	for name, local := range map[string]bool{"remote": false, "local": true} {
		t.Run(name, func(t *testing.T) {
			was := journeyLocal
			journeyLocal = func(*Spec) bool { return local }
			defer func() { journeyLocal = was }()
			browserJourneyIn(t, remote, local)
		})
	}
}

func browserJourneyIn(t *testing.T, remote string, local bool) {
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Errorf("the page reached %s", r.URL.Path) }))
	defer outside.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if len(r.Cookies()) > 0 {
			t.Error("cookies of another run")
		}
		http.SetCookie(w, &http.Cookie{Name: "seen", Value: "seen-1"})
		fmt.Fprintf(w, `<title>Shop</title><img src="%[1]s/pixel"><iframe src="%[1]s/frame"></iframe>
<form action="/home" target="_blank"><input name="user"><input type="password" name="password"><select name="lang"><option>English<option>Deutsch</select><button>Sign In</button></form>
<script>for(const f of [()=>new WebSocket("%[2]s/ws"),()=>new Worker(URL.createObjectURL(new Blob(["fetch('%[1]s/worker')"]))),()=>fetch("%[1]s/fetch").catch(()=>{}),()=>window.open("%[1]s/window")&&0,()=>new WebSocket.prototype.constructor("%[2]s/ws2"),()=>new (document.body.appendChild(document.createElement("iframe")).contentWindow.WebSocket)("%[2]s/ws3"),()=>new SharedWorker("/shared.js"),()=>navigator.serviceWorker.register("/sw.js"),()=>{const l=document.createElement("link");l.rel="preconnect";l.href="%[1]s";document.head.append(l)},()=>navigator.sendBeacon("%[1]s/beacon")])try{f()}catch(e){console.error(e.message)}</script>`,
			outside.URL, "ws"+strings.TrimPrefix(outside.URL, "http"))
	})
	var sockets atomic.Int32
	mux.HandleFunc("GET /ws", func(w http.ResponseWriter, r *http.Request) {
		if c, err := websocket.Accept(w, r, nil); err == nil {
			sockets.Add(1)
			c.CloseNow()
		}
	})
	for _, name := range []string{"/shared.js", "/sw.js"} {
		mux.HandleFunc("GET "+name, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprintf(w, "fetch('%[1]s/from-worker').catch(()=>{});new WebSocket('%[2]s/from-worker')", outside.URL, "ws"+strings.TrimPrefix(outside.URL, "http"))
		})
	}
	mux.HandleFunc("GET /home", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("password") != "hunter-22" || r.FormValue("lang") != "Deutsch" {
			w.WriteHeader(403)
		}
		fmt.Fprint(w, `<h1></h1><p id="pw" title="hunter-22">hunter-22</p><p id="cut"><b>hunt</b>er-22</p><div id="shade"></div><input id="pin" value="7"><script>new WebSocket("ws://"+location.host+"/ws");const s=document.querySelector("#shade").attachShadow({mode:"closed"});s.innerHTML="<p>hunter-22</p><input type=password value=hidden-1>"</script><script>setTimeout(()=>document.querySelector("h1").textContent="Hello ada",400)</script>`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s := &Spec{Type: TypeBrowserJourney, RemoteBrowser: remote, TimeoutMs: 40000, Journey: &Journey{Secrets: map[string]string{"PASSWORD": "hunter-22"}, Screenshot: true,
		Steps: []JourneyStep{
			{Name: "Open", Action: "open", URL: srv.URL + "/", Expects: []JourneyExpect{{From: "title", Operator: "==", Value: "Shop"}, {From: "cookie", Expr: "seen", Operator: "exists"}}},
			{Name: "User", Action: "fill", Selector: "input[name=user]", Value: "ada"},
			{Name: "Password", Action: "fill", Selector: "input[name=password]", Value: "{{PASSWORD}}"},
			{Name: "Language", Action: "select", Selector: "select", Value: "Deutsch"},
			{Name: "Sign in", Action: "click", Selector: "button", Expects: []JourneyExpect{{From: "css", Expr: "h1", Operator: "==", Value: "Hello ada"}, {From: "url", Operator: "contains", Value: "/home"}}},
		}}}
	for range 2 {
		r := runJourney(t, s)
		b, _ := json.MarshalIndent(r.Journey, "", " ")
		if !r.Up {
			t.Fatalf("%q %s", r.Message, b)
		}
		if strings.Contains(string(b), "hunter-22") {
			t.Fatalf("%s", b)
		}
		if testing.Verbose() {
			t.Logf("%s in %s", r.Message, r.Latency)
		}
	}
	// A local browser opens WebSockets to listed hosts, a remote one none.
	if got := sockets.Load() > 0; got != local {
		t.Errorf("opened a WebSocket: %v", got)
	}
	s.Journey.Secrets["PIN"] = "42"
	s.Journey.Steps = append(s.Journey.Steps, JourneyStep{Name: "PIN", Action: "fill", Selector: "#pin", Value: "{{PIN}}"}, JourneyStep{Name: "Cart", Action: "click", Selector: "#cart", TimeoutMs: 500})
	r := runJourney(t, s)
	if r.Up || r.Message != "step 7 (Cart): the element #cart did not show" || len(r.Screenshot) == 0 {
		t.Fatalf("%q, picture %d", r.Message, len(r.Screenshot))
	}
	if out := os.Getenv("WMI_TEST_BROWSER_SHOT"); out != "" {
		os.WriteFile(out, r.Screenshot, 0600)
	}
}
