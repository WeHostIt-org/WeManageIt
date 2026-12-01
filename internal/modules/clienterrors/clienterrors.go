// Package clienterrors receives error reports from the web app and
// WeManageIt Desktop: errors they catch (a crashed page, a failed chunk
// load) are sent to POST /api/client-errors, which writes one warn line to
// Core's log with the person and request ID. Nothing is stored. Every field
// is untrusted: it is cut to its limit and cleaned of line breaks and
// control characters, so a report cannot forge log lines, and the page
// address loses its query string and fragment, which may hold tokens.
package clienterrors

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"wemanageit/internal/platform"
)

const (
	clientErrorBodyLimit = 16 << 10
	// clientErrorRate is the reports one person may send: a burst of
	// clientErrorBurst, then one every six seconds.
	clientErrorRate  = rate.Limit(1.0 / 6)
	clientErrorBurst = 10
)

// clientErrorLimits are the field limits in bytes.
var clientErrorLimits = struct{ message, stack, componentStack, url, userAgent, appVersion int }{
	message: 1000, stack: 8000, componentStack: 4000, url: 1000, userAgent: 300, appVersion: 64,
}

// ClientError is a report from the web app or WeManageIt Desktop.
type ClientError struct {
	Message        string `json:"message"`
	Stack          string `json:"stack"`
	ComponentStack string `json:"component_stack"`
	URL            string `json:"url"`
	UserAgent      string `json:"user_agent"`
	AppVersion     string `json:"app_version"`
}

// Module answers POST /api/client-errors, with a rate limit per person.
type Module struct {
	// Logger writes the reports; nil is slog.Default().
	Logger *slog.Logger
	mu     sync.Mutex
	users  map[string]*clientErrorLimiter
	now    func() time.Time
}

type clientErrorLimiter struct {
	limiter *rate.Limiter
	seen    time.Time
}

// New returns a Module logging to slog.Default().
func New() *Module {
	return &Module{users: map[string]*clientErrorLimiter{}, now: time.Now}
}

// Register adds POST /api/client-errors.
func (c *Module) Register(private *http.ServeMux) {
	private.HandleFunc("POST /api/client-errors", c.report)
}

// allow reports whether user may send another report now.
func (c *Module) allow(user string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	// People who stopped sending are forgotten, so the map stays small.
	if len(c.users) > 1000 {
		for id, l := range c.users {
			if now.Sub(l.seen) > 10*time.Minute {
				delete(c.users, id)
			}
		}
	}
	l := c.users[user]
	if l == nil {
		l = &clientErrorLimiter{limiter: rate.NewLimiter(clientErrorRate, clientErrorBurst)}
		c.users[user] = l
	}
	l.seen = now
	return l.limiter.AllowN(now, 1)
}

func (c *Module) report(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	// Reports come from the person's own browser or desktop session, not
	// from API keys or run tokens.
	if u.ID == "" || r.Header.Get("Authorization") != "" {
		platform.Error(w, 403, "Client errors are reported from a browser or desktop session")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, clientErrorBodyLimit)
	var in ClientError
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			platform.Error(w, 413, "The report is larger than 16 KB")
			return
		}
		platform.Error(w, 400, "Invalid request body")
		return
	}
	if !c.allow(u.ID) {
		w.Header().Set("Retry-After", "60")
		platform.Error(w, 429, "Too many error reports; try again in a minute")
		return
	}
	l := clientErrorLimits
	logger := c.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.WarnContext(r.Context(), "Client error",
		"user_id", u.ID,
		"request_id", platform.RequestID(r.Context()),
		"message", platform.CleanLogText(in.Message, l.message),
		"stack", platform.CleanLogText(in.Stack, l.stack),
		"component_stack", platform.CleanLogText(in.ComponentStack, l.componentStack),
		"url", platform.CleanLogText(pageAddress(in.URL), l.url),
		"user_agent", platform.CleanLogText(in.UserAgent, l.userAgent),
		"app_version", platform.CleanLogText(in.AppVersion, l.appVersion))
	w.WriteHeader(http.StatusNoContent)
}

// pageAddress is a page's address without its query string, fragment or
// user information, which may hold tokens.
func pageAddress(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.RawQuery, u.Fragment, u.RawFragment, u.User, u.ForceQuery = "", "", "", nil, false
	return u.String()
}
