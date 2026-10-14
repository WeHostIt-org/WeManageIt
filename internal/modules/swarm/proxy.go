package swarm

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"
)

// engineProxy serves a manager reached through its agent on a loopback
// address, so the docker CLI can talk to it. Requests must start with a
// random path prefix the CLI is given in DOCKER_HOST; anything else is
// refused, so other local processes cannot use the proxy.
func engineProxy(ctx context.Context, transport http.RoundTripper, agent string) (host string, stop func(), err error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	b := make([]byte, 16)
	if _, err = rand.Read(b); err != nil {
		listener.Close()
		return "", nil, err
	}
	prefix := "/" + hex.EncodeToString(b)
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host, r.Out.Host = "http", agent, agent
			r.Out.URL.Path = strings.TrimPrefix(r.In.URL.Path, prefix)
			r.Out.URL.RawPath = ""
		},
		FlushInterval: -1,
	}
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != prefix && !strings.HasPrefix(r.URL.Path, prefix+"/") {
				http.Error(w, "Not found", http.StatusNotFound)
				return
			}
			proxy.ServeHTTP(w, r)
		})}
	go func() { _ = server.Serve(listener) }()
	return "tcp://" + listener.Addr().String() + prefix, func() { _ = server.Close() }, nil
}
