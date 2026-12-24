//go:build !probe_lean

package probe

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
)

// proxyLog drops what a page's broken connections would log.
var proxyLog = log.New(io.Discard, "", 0)

// listen starts the proxy a local browser goes through.
func (n *pageNet) listen() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("the page's proxy: %w", err)
	}
	n.proxy = "http://" + ln.Addr().String()
	srv := &http.Server{Handler: http.HandlerFunc(n.serve), ErrorLog: proxyLog, BaseContext: func(net.Listener) context.Context { return n.ctx }}
	n.srv = srv
	go srv.Serve(ln)
	return nil
}

// serve is the proxy a local browser goes through.
func (n *pageNet) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		n.tunnel(w, r)
		return
	}
	if r.URL.Scheme != "http" || !n.any && !addressAllowed(n.hosts, r.URL) {
		http.Error(w, "This check may not reach that host", http.StatusForbidden)
		return
	}
	(&httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.RawQuery, p.Out.Host = p.In.URL.RawQuery, p.In.Host
		},
		Transport: n.transport, FlushInterval: -1, ErrorLog: proxyLog,
		// The browser sees a connection that failed, not an answer.
		ErrorHandler: func(http.ResponseWriter, *http.Request, error) { panic(http.ErrAbortHandler) },
	}).ServeHTTP(w, r)
}

func (n *pageNet) tunnel(w http.ResponseWriter, r *http.Request) {
	if !n.any && !hostAllowed(n.hosts, r.Host) {
		http.Error(w, "This check may not reach that host", http.StatusForbidden)
		return
	}
	up, err := n.dial(n.ctx, r.Host)
	if err != nil {
		http.Error(w, "The host cannot be reached", http.StatusBadGateway)
		return
	}
	defer up.Close()
	hj, ok := w.(http.Hijacker)
	if !ok {
		return
	}
	down, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer down.Close()
	defer context.AfterFunc(n.ctx, func() { up.Close(); down.Close() })()
	if _, err := io.WriteString(down, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { io.Copy(up, buf); done <- struct{}{} }()
	go func() { io.Copy(down, up); done <- struct{}{} }()
	<-done
}
