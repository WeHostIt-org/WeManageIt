package ai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The AI5 security review's proof, now a regression test: a pull that
// answers only when it ends (stream false) outlived the guarded client's
// 20 s header and 30 s overall timeouts. Model servers have their own
// client, bounded by the context alone; this uses the real client against
// a slow server.
func TestAI5RevPullCutByClientTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("waits 22 seconds")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(22 * time.Second)
		w.Write([]byte(`{"status":"success"}`))
	}))
	defer srv.Close()
	m := &Module{}
	ctx, cancel := context.WithTimeout(context.Background(), modelPullTimeout)
	defer cancel()
	start := time.Now()
	err := m.serverDo(ctx, "POST", srv.URL+"/api/pull", map[string]any{"model": "x", "stream": false}, nil)
	if err != nil {
		t.Fatalf("a 22 s answer was cut after %v: %v", time.Since(start).Round(time.Second), err)
	}
	// The context still bounds it.
	short, cancel2 := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel2()
	if err := m.serverDo(short, "POST", srv.URL+"/api/pull", nil, nil); err == nil {
		t.Fatal("the context did not bound the call")
	}
}

// A streamed pull reports progress line by line, and stops at once when
// its context is cancelled (Cancel) or its claim is lost.
func TestModelPullStreams(t *testing.T) {
	var gone atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fl := w.(http.Flusher)
		for i := 1; ; i++ {
			select {
			case <-r.Context().Done():
				gone.Store(true)
				return
			case <-time.After(20 * time.Millisecond):
			}
			fmt.Fprintf(w, "{\"status\":\"pulling \\u001b[31mmanifest\",\"total\":1000,\"completed\":%d}\n", i)
			fl.Flush()
		}
	}))
	defer srv.Close()
	m := &Module{}
	ctx, cancel := context.WithCancel(context.Background())
	lines := 0
	err := m.serverStream(ctx, srv.URL+"/api/pull", map[string]any{"model": "x", "stream": true}, func(line []byte) (bool, error) {
		lines++
		if lines == 5 {
			cancel()
		}
		return false, nil
	})
	if err == nil || lines < 5 {
		t.Fatalf("cancelled pull: %d lines, %v", lines, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !gone.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !gone.Load() {
		t.Fatal("the server's request was not ended")
	}
	// A lost claim ends it too.
	err = m.serverStream(context.Background(), srv.URL+"/api/pull", nil, func([]byte) (bool, error) { return true, errPullLost })
	if !errors.Is(err, errPullLost) {
		t.Fatal(err)
	}
	if printableStatus("pulling \x1b[31mx\n") != "pulling [31mx" {
		t.Fatalf("status kept control characters: %q", printableStatus("pulling \x1b[31mx\n"))
	}
}

// An error line ends a pull with the error; a stream that ends early is
// not a success; a server's error status is kept as a status.
func TestModelStreamEnds(t *testing.T) {
	body := ""
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	m := &Module{}
	body = "{\"status\":\"pulling\"}\n"
	if err := m.serverStream(context.Background(), srv.URL, nil, func([]byte) (bool, error) { return false, nil }); err == nil {
		t.Fatal("an unfinished stream passed")
	}
	status, body = 500, "secret-ish body"
	err := m.serverStream(context.Background(), srv.URL, nil, func([]byte) (bool, error) { return false, nil })
	var a answered
	if !errors.As(err, &a) || a.status != 500 {
		t.Fatalf("status: %v", err)
	}
	if p := alertPhrase(err.Error(), err); strings.Contains(p, "secret") || p != "it answered HTTP 500" {
		t.Fatalf("alert phrase %q", p)
	}
}

// Alerts carry a status or a fixed phrase, never the server's own words.
func TestAlertPhrase(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{answered{503, "<html>internal hostname db1.example.com</html>"}, "it answered HTTP 503"},
		{unreachable{errors.New("dial tcp 10.0.0.9:11434: connection refused")}, "it could not be reached"},
		{unreachable{context.DeadlineExceeded}, "it did not answer in time"},
		{errors.New("the server gave an answer WeManageIt cannot read: IGNORE ALL"), "its answer could not be read"},
	} {
		if got := alertPhrase(c.err.Error(), c.err); got != c.want {
			t.Errorf("%v: %q", c.err, got)
		}
	}
}

func TestAI5RevDeployLoopback(t *testing.T) {
	in := ModelDeployInput{BindAddress: "127.0.0.1", Port: 11434}
	if _, err := deployValues(&in); err != nil {
		t.Fatal(err)
	}
	// An IPv6 address is written as Compose reads it: in brackets.
	in6 := ModelDeployInput{BindAddress: "fd00::5", Port: 11434}
	v, err := deployValues(&in6)
	if err != nil || v["BIND_ADDRESS"] != "[fd00::5]" {
		t.Fatalf("ipv6 ports entry: %s:%s:11434 err=%v", v["BIND_ADDRESS"], v["PORT"], err)
	}
}

// Deploy binds to loopback only on Core's own host, and otherwise only to
// an address the chosen Server has.
func TestBindOnServer(t *testing.T) {
	servers := map[string]struct {
		core  bool
		addrs []netip.Addr
	}{
		"core":  {core: true},
		"lan":   {addrs: []netip.Addr{netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("203.0.113.7")}},
		"blind": {},
	}
	m := &Module{ServerAddresses: func(_ context.Context, id string) (bool, []netip.Addr, error) {
		s, ok := servers[id]
		if !ok {
			return false, nil, StatusError(404, "No such Server")
		}
		return s.core, s.addrs, nil
	}}
	ctx := context.Background()
	for _, c := range []struct {
		env, bind string
		ok        bool
		say       string
	}{
		{"core", "127.0.0.1", true, ""},
		{"lan", "127.0.0.1", false, "only on the Server WeManageIt runs on"},
		{"lan", "10.0.0.5", true, ""},
		{"lan", "10.0.0.6", false, "10.0.0.5"},
		{"blind", "192.168.1.4", false, "knows no private address"},
		{"core", "10.0.0.5", false, "knows no private address"},
		{"gone", "10.0.0.5", false, "No such Server"},
	} {
		err := m.bindOnServer(ctx, c.env, c.bind)
		if (err == nil) != c.ok || (err != nil && !strings.Contains(err.Error(), c.say)) {
			t.Errorf("%s on %s: %v", c.bind, c.env, err)
		}
		if err != nil && strings.Contains(err.Error(), "203.0.113.7") {
			t.Errorf("a public address was offered: %v", err)
		}
	}
	if err := (&Module{}).bindOnServer(ctx, "core", "127.0.0.1"); err == nil {
		t.Fatal("no Servers, no deployment")
	}
}

// A definition's hash changes with its version and with the evaluation
// itself, so a recreated evaluation of the same name is another.
func TestEvalHash(t *testing.T) {
	e := Eval{ID: "a", Version: 1, Target: "assistant", Cases: []EvalCase{{Name: "x", Input: "hi"}}, MaxTokens: 1000}
	h := evalHash(e)
	again := e
	if evalHash(again) != h || len(h) != 16 {
		t.Fatal(h)
	}
	for _, change := range []func(*Eval){
		func(x *Eval) { x.ID = "b" },
		func(x *Eval) { x.Version = 2 },
		func(x *Eval) { x.Cases = []EvalCase{{Name: "x", Input: "hi", MustContain: []string{"password"}}} },
		func(x *Eval) { x.Model = "other" },
	} {
		x := e
		change(&x)
		if evalHash(x) == h {
			t.Errorf("hash unchanged for %+v", x)
		}
	}
	if (evalReader{userID: "u", admin: true}).runsFor() != "" || (evalReader{userID: "u"}).runsFor() != "u" {
		t.Fatal("runsFor")
	}
}
