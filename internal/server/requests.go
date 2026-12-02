package server

import (
	"bufio"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Requests wraps everything Core serves: it gives each request an ID, logs
// it when it ends and turns a handler's panic into a logged 500.
//
// The ID is the request's own X-Request-ID when that is 8 to 64 letters,
// digits, dashes and underscores (as a reverse proxy, or a standby Core
// forwarding to the active one, sends it), otherwise a new one. It is in the
// request's context (platform.RequestID), its X-Request-ID header (so it is
// forwarded), the response's X-Request-ID header, every request log line
// and, through platform.Error, every error response's request_id.
//
// Request lines are debug for answered requests, info for 4xx and error
// for 5xx, so the default info level logs only what went wrong; set
// WMI_LOG_LEVEL=debug for every request. A line names the route pattern
// that answered (such as "GET /api/jobs/{id}"), never the query string,
// headers or cookies; the path itself only for the web app and other
// unrouted requests, with public link tokens cut off.
func Requests(next http.Handler, route func(*http.Request) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := r.Header.Get(platform.RequestIDHeader)
		if !platform.ValidRequestID(id) {
			id = platform.ID()
		}
		r.Header.Set(platform.RequestIDHeader, id)
		r = r.WithContext(platform.WithRequestID(r.Context(), id))
		w.Header().Set(platform.RequestIDHeader, id)
		rec := &requestRecorder{ResponseWriter: w, id: id}
		defer func() {
			if p := recover(); p != nil {
				if p == http.ErrAbortHandler {
					panic(p)
				}
				slog.ErrorContext(r.Context(), "Request handler panicked", requestAttrs(r, route, rec, start, 500, "panic", fmt.Sprint(p), "stack", string(debug.Stack()))...)
				if !rec.wroteHeader && !rec.hijacked {
					platform.Error(rec, 500, "Internal server error")
				}
				return
			}
			status := rec.status
			if status == 0 {
				status = 200
			}
			level := slog.LevelDebug
			switch {
			case rec.hijacked:
				status = 101
			case status >= 500:
				level = slog.LevelError
			case status >= 400:
				level = slog.LevelInfo
			}
			logger := slog.Default()
			if logger.Enabled(r.Context(), level) {
				logger.Log(r.Context(), level, "Request", requestAttrs(r, route, rec, start, status)...)
			}
		}()
		next.ServeHTTP(rec, r)
	})
}

// requestAttrs are a request line's attributes, then extra.
func requestAttrs(r *http.Request, route func(*http.Request) string, rec *requestRecorder, start time.Time, status int, extra ...any) []any {
	attrs := []any{"request_id", rec.id, "method", r.Method}
	pattern := ""
	if route != nil {
		pattern = route(r)
	}
	if pattern != "" && pattern != "/" {
		attrs = append(attrs, "route", pattern)
	} else {
		attrs = append(attrs, "path", logPath(r.URL.Path))
	}
	attrs = append(attrs, "status", status, "bytes", rec.bytes, "duration_ms", time.Since(start).Milliseconds(), "remote", platform.ClientIP(r))
	return append(attrs, extra...)
}

// logPath is a request path fit for the log: public link tokens cut off,
// no control characters, at most 200 bytes.
func logPath(p string) string {
	for _, prefix := range []string{"/s/", "/hooks/", "/files-api/s/"} {
		if strings.HasPrefix(p, prefix) {
			return prefix + "…"
		}
	}
	return platform.CleanLogText(p, 200)
}

// requestRecorder captures the status and size, and passes on flushes and
// hijacks.
type requestRecorder struct {
	http.ResponseWriter
	id          string
	status      int
	bytes       int64
	wroteHeader bool
	hijacked    bool
}

// header sets the ID again before the header is written: a handler that
// copies another response's header (a standby's reverse proxy) adds its
// own copy.
func (r *requestRecorder) header() {
	if !r.wroteHeader {
		r.ResponseWriter.Header().Set(platform.RequestIDHeader, r.id)
	}
}

func (r *requestRecorder) WriteHeader(code int) {
	r.header()
	if !r.wroteHeader && code >= 200 {
		r.status, r.wroteHeader = code, true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *requestRecorder) Write(b []byte) (int, error) {
	r.header()
	if !r.wroteHeader {
		r.status, r.wroteHeader = 200, true
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

func (r *requestRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *requestRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("hijacking is not supported")
	}
	r.hijacked = true
	return h.Hijack()
}

func (r *requestRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
