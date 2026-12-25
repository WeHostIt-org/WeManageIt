package agent

import (
	"net/url"
	"path"
	"slices"
	"strings"

	"wemanageit/internal/agentprotocol"
)

// proxyPages picks page views out of an access log for Web Analytics. What
// is not a page of the hosts asked for never leaves the server.
type proxyPages struct {
	hosts, query []string
	list         []agentprotocol.ProxyPage
	dropped      int
	// nameless counts lines without a host.
	nameless int
}

func newProxyPages(in agentprotocol.ProxyLogRequest) *proxyPages {
	if len(in.Hosts) == 0 {
		return nil
	}
	return &proxyPages{hosts: in.Hosts, query: in.Query, list: []agentprotocol.ProxyPage{}}
}

func (p *proxyPages) add(a accessLine) {
	host := strings.TrimSuffix(strings.ToLower(a.Host), ".")
	if i := strings.LastIndexByte(host, ':'); i > 0 && !strings.Contains(host[i:], "]") {
		host = host[:i]
	}
	if host == "" {
		p.nameless++
		return
	}
	if !slices.ContainsFunc(p.hosts, func(h string) bool { return host == h || strings.HasSuffix(host, "."+h) }) {
		return
	}
	if a.Method != "GET" || (a.Status != 304 && (a.Status < 200 || a.Status > 299)) {
		return
	}
	raw, query, _ := strings.Cut(a.Path, "?")
	if !strings.HasPrefix(raw, "/") || !isPage(raw) {
		return
	}
	if len(p.list) >= agentprotocol.MaxProxyPages {
		p.dropped++
		return
	}
	if len(raw) > 500 {
		raw = raw[:500]
	}
	if query != "" {
		kept := url.Values{}
		if q, err := url.ParseQuery(query); err == nil {
			for _, k := range p.query {
				if v := q.Get(k); v != "" {
					kept.Set(k, clipText(v, 200))
				}
			}
		}
		if len(kept) > 0 {
			raw += "?" + kept.Encode()
		}
	}
	referrer, _, _ := strings.Cut(a.Referrer, "?")
	p.list = append(p.list, agentprotocol.ProxyPage{At: a.At.UTC(), Client: a.Client, Host: clipText(host, 253), Path: raw, Referrer: clipText(referrer, 500), UserAgent: clipText(a.UserAgent, 500), Signal: a.Signal})
}

// isPage says whether a path is a page rather than one of its files or an
// API.
func isPage(p string) bool {
	low := strings.ToLower(p)
	for _, prefix := range []string{"/api/", "/.well-known/", "/_next/", "/wp-json/", "/wp-admin/", "/static/", "/assets/"} {
		if strings.HasPrefix(low, prefix) {
			return false
		}
	}
	switch path.Ext(low) {
	case "", ".html", ".htm", ".xhtml", ".php", ".asp", ".aspx", ".jsp":
		return true
	}
	// A dot in a slug (/release-1.2) is no file type.
	ext := path.Ext(low)[1:]
	return strings.Trim(ext, "0123456789") == ""
}
