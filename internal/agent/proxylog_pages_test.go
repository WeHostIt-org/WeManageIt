package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// TestProxyPages: only pages of the hosts asked for are returned, without
// the query parameters nobody asked for.
func TestProxyPages(t *testing.T) {
	g := newProxyAgg()
	g.pages = newProxyPages(agentprotocol.ProxyLogRequest{Hosts: []string{"example.com"}, Query: []string{"utm_source"}})
	line := func(host, method, path, status, extra string) string {
		return `{"StartUTC":"2026-12-01T12:00:00Z","ClientHost":"203.0.113.7","RequestHost":"` + host + `","RequestMethod":"` + method + `","RequestPath":"` + path + `","DownstreamStatus":` + status + extra + `}`
	}
	for _, l := range []string{
		line("www.example.com", "GET", "/pricing?token=secret&utm_source=news", "200", `,"request_User-Agent":"Mozilla/5.0","request_Referer":"https://example.org/a?q=secret","request_Sec-Gpc":"1"`),
		line("example.com:443", "GET", "/docs/v1.2", "304", ""),
		line("example.com", "GET", "/app.js", "200", ""),
		line("example.com", "GET", "/api/users", "200", ""),
		line("example.com", "POST", "/contact", "200", ""),
		line("example.com", "GET", "/gone", "404", ""),
		line("badexample.com", "GET", "/", "200", ""),
		line("other.example.org", "GET", "/", "200", ""),
	} {
		a, _, ok := parseAccessLine(l)
		if !ok {
			t.Fatal(l)
		}
		g.add(a, time.Now())
	}
	res := emptyProxyLog(agentprotocol.ProxyOK, "")
	g.result(&res, 10)
	if len(res.Pages) != 2 || res.Lines != 8 || len(res.Top)+len(res.Events)+len(res.Minutes) != 0 {
		t.Fatalf("%+v", res)
	}
	p := res.Pages[0]
	if p.Path != "/pricing?utm_source=news" || p.Host != "www.example.com" || p.Referrer != "https://example.org/a" || !p.Signal {
		t.Fatalf("%+v", p)
	}
	if b, _ := json.Marshal(res); strings.Contains(string(b), "secret") {
		t.Fatalf("a query string left the server: %s", b)
	}
	// The common log format has no host, which is said.
	g = newProxyAgg()
	g.pages = newProxyPages(agentprotocol.ProxyLogRequest{Hosts: []string{"example.com"}})
	a, _, _ := parseAccessLine(`203.0.113.7 - - [01/Dec/2026:11:58:10 +0000] "GET / HTTP/1.1" 200 - "-" "x" 1 "r" "-" 3ms`)
	g.add(a, time.Now())
	res = emptyProxyLog(agentprotocol.ProxyOK, "")
	if g.result(&res, 10); !strings.Contains(res.Message, "JSON") {
		t.Fatalf("%+v", res)
	}
}
