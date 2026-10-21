package tracing

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
)

// Default is Core's tracer. Its exports use the transport Go started with,
// so they are never traced themselves.
var Default = New(&http.Client{Transport: base()})

var (
	baseOnce sync.Once
	baseRT   *http.Transport
)

// base is http.DefaultTransport as Go set it up, before Install wraps it.
func base() *http.Transport {
	baseOnce.Do(func() {
		if t, ok := http.DefaultTransport.(*http.Transport); ok {
			baseRT = t
		} else if w, ok := http.DefaultTransport.(*transport); ok {
			baseRT, _ = w.next.(*http.Transport)
		}
		if baseRT == nil {
			baseRT = &http.Transport{Proxy: http.ProxyFromEnvironment}
		}
	})
	return baseRT
}

// CloneDefault is a copy of Go's default transport, for clients that
// change its settings; wrap the client's transport with Wrap to trace it.
// Use it instead of asserting http.DefaultTransport's type, which Install
// changes.
func CloneDefault() *http.Transport { return base().Clone() }

// Install traces every request made through http.DefaultTransport (and so
// http.DefaultClient and clients without a transport of their own).
func Install() {
	b := base()
	http.DefaultTransport = Wrap(b)
}

// Wrap traces requests made through next: a client span per request, with
// the trace context sent on in a traceparent header.
func Wrap(next http.RoundTripper) http.RoundTripper {
	if _, ok := next.(*transport); ok {
		return next
	}
	return &transport{next: next}
}

type transport struct{ next http.RoundTripper }

// redact keeps the parts of a URL that are safe in a trace: no user
// information and no query, which often carry credentials.
func redact(u *url.URL) string {
	c := *u
	c.User, c.RawQuery, c.ForceQuery, c.Fragment = nil, "", false, ""
	return c.String()
}

func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	// Off, requests go out untouched: no span and no traceparent header.
	if c := Default.config(); !c.Enabled || !c.Traces {
		return t.next.RoundTrip(r)
	}
	ctx, span := Default.Start(r.Context(), "HTTP "+r.Method, Client)
	span.Set("http.request.method", r.Method)
	span.Set("url.full", redact(r.URL))
	span.Set("server.address", r.URL.Hostname())
	if p := r.URL.Port(); p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			span.Set("server.port", n)
		}
	}
	r = r.Clone(ctx)
	r.Header.Set("Traceparent", span.Context().Traceparent())
	res, err := t.next.RoundTrip(r)
	if err != nil {
		span.Fail(err.Error())
		span.End()
		return nil, err
	}
	span.Set("http.response.status_code", res.StatusCode)
	if res.StatusCode >= 500 {
		span.Fail(res.Status)
	}
	span.End()
	return res, nil
}

// Middleware starts a server span for every request next answers whose
// route is not "" (static files are left out), continuing the caller's
// trace when the request carries a traceparent header. route names the
// request's route pattern.
func Middleware(next http.Handler, route func(*http.Request) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := Default.config()
		if !c.Enabled || !c.Traces {
			next.ServeHTTP(w, r)
			return
		}
		p := route(r)
		if p == "" {
			next.ServeHTTP(w, r)
			return
		}
		ctx := r.Context()
		if parent, ok := Parse(r.Header.Get("Traceparent")); ok {
			ctx = WithRemote(ctx, parent)
		}
		ctx, span := Default.Start(ctx, p, Server)
		span.Set("http.request.method", r.Method)
		span.Set("http.route", p)
		span.Set("url.path", r.URL.Path)
		rec := &recorder{ResponseWriter: w}
		defer func() {
			code := rec.status
			if code == 0 {
				code = 200
			}
			if rec.hijacked {
				code = 101
			}
			span.Set("http.response.status_code", code)
			if code >= 500 {
				span.Fail(http.StatusText(code))
			}
			span.End()
		}()
		next.ServeHTTP(rec, r.WithContext(ctx))
	})
}

// recorder captures the status code, and passes on flushes and hijacks.
type recorder struct {
	http.ResponseWriter
	status   int
	hijacked bool
}

func (r *recorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = 200
	}
	return r.ResponseWriter.Write(b)
}

func (r *recorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *recorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("hijacking is not supported")
	}
	r.hijacked = true
	return h.Hijack()
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
