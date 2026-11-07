package routes

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Responses of /r are served on Core's own origin, so every one of them is
// sandboxed: a page a route returns runs in an opaque origin, cannot read
// Core's cookies or call /api as the visitor, submit forms, or register a
// service worker. A separate origin for /r is the stronger fix and is left
// for later (docs/security/03-http-routes.md).

// rawPolicy is the Content-Security-Policy of run routes' responses.
const rawPolicy = "sandbox allow-scripts allow-forms allow-popups; default-src 'self' 'unsafe-inline' data: blob:; form-action 'none'; base-uri 'none'; frame-ancestors 'self'"

// staticPolicy is the Content-Security-Policy of static routes' files:
// forms may post to Core's routes only.
const staticPolicy = "sandbox allow-scripts allow-forms allow-popups allow-downloads; default-src 'self' 'unsafe-inline' data: blob:; form-action 'self'; base-uri 'none'; frame-ancestors 'self'"

// sandbox sets the headers every /r and /hooks response carries.
func sandbox(h http.Header, policy string) {
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Referrer-Policy", "no-referrer")
}

// blockedCustom are x- headers a raw response may not set: they change
// how browsers or a proxy in front of Core treat the response.
var blockedCustom = map[string]bool{
	"x-frame-options": true, "x-content-type-options": true, "x-xss-protection": true, "x-permitted-cross-domain-policies": true,
	"x-dns-prefetch-control": true, "x-download-options": true, "x-ua-compatible": true, "x-sendfile": true, "x-lighttpd-send-file": true,
	"x-forwarded-for": true, "x-forwarded-host": true, "x-forwarded-proto": true, "x-real-ip": true, "x-wmi-request": true,
}

// rawHeader reports whether a raw response may set a header: the content
// headers, caching and redirects, and custom x- headers.
func rawHeader(name string) bool {
	k := strings.ToLower(strings.TrimSpace(name))
	switch k {
	case "content-type", "content-disposition", "content-language", "cache-control", "expires", "location", "etag", "last-modified", "vary", "retry-after":
		return true
	}
	return strings.HasPrefix(k, "x-") && !blockedCustom[k] && !strings.HasPrefix(k, "x-accel-") && !strings.HasPrefix(k, "x-wmi-")
}

// Signatures.
//
// A signed route checks, with the route's secret:
//
//	X-WMI-Timestamp: unix seconds, within 5 minutes of Core's clock
//	X-WMI-Delivery:  an ID unique to the delivery (1–128 of A-Z a-z 0-9 . _ : -)
//	X-WMI-Signature: sha256=<hex HMAC-SHA256 of
//	                 timestamp "." delivery "." METHOD "." path?query "." body>
//
// where path?query is the request URI as sent (/r/orders/7?page=2). Each
// delivery ID is accepted once. Legacy routes, flagged insecure, still
// accept an HMAC of the body alone, in X-WMI-Signature or
// X-Hub-Signature-256, which can be replayed and leaves the query and path
// unsigned.

// signatureWindow is how far a signed request's timestamp may be from now.
const signatureWindow = 5 * time.Minute

var deliveryID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

var (
	errSignature = errors.New("The request signature does not match")
	errTimestamp = errors.New("Send X-WMI-Timestamp: the request's unix time, within 5 minutes")
	errDelivery  = errors.New("Send X-WMI-Delivery: an ID unique to the delivery")
	errReplayed  = errors.New("This delivery was already received")
)

// signatureBase is what a signed request's HMAC covers.
func signatureBase(timestamp, delivery, method, uri string, body []byte) []byte {
	b := make([]byte, 0, len(timestamp)+len(delivery)+len(method)+len(uri)+len(body)+4)
	b = append(b, timestamp...)
	b = append(b, '.')
	b = append(b, delivery...)
	b = append(b, '.')
	b = append(b, method...)
	b = append(b, '.')
	b = append(b, uri...)
	b = append(b, '.')
	return append(b, body...)
}

func sign(key string, data []byte) string {
	h := hmac.New(sha256.New, []byte(key))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// givenSignature is the hex signature a request sends.
func givenSignature(r *http.Request, legacy bool) string {
	given := r.Header.Get("X-WMI-Signature")
	if given == "" && legacy {
		given = r.Header.Get("X-Hub-Signature-256")
	}
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(given), "sha256="))
}

// verify checks a request's signature with key at now and returns the
// delivery ID to record ("" for a legacy body signature).
func verify(key string, r *http.Request, body []byte, legacy bool, now time.Time) (string, error) {
	given := givenSignature(r, legacy)
	ts := r.Header.Get("X-WMI-Timestamp")
	if legacy && ts == "" {
		if given == "" || !hmac.Equal([]byte(sign(key, body)), []byte(given)) {
			return "", errSignature
		}
		return "", nil
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return "", errTimestamp
	}
	if d := now.Sub(time.Unix(sec, 0)); d > signatureWindow || d < -signatureWindow {
		return "", errTimestamp
	}
	delivery := r.Header.Get("X-WMI-Delivery")
	if !deliveryID.MatchString(delivery) {
		return "", errDelivery
	}
	want := sign(key, signatureBase(ts, delivery, r.Method, r.URL.RequestURI(), body))
	if given == "" || !hmac.Equal([]byte(want), []byte(given)) {
		return "", errSignature
	}
	return delivery, nil
}

// signed checks a signed route's request and records its delivery.
func (m *Module) signed(r *http.Request, route Route, body []byte) error {
	var sealed string
	if m.DB.QueryRow(r.Context(), `SELECT secret FROM http_routes WHERE id=$1`, route.ID).Scan(&sealed) != nil || sealed == "" {
		return errSignature
	}
	key, err := m.Vault.Open(sealed)
	if err != nil {
		return errSignature
	}
	delivery, err := verify(key, r, body, route.LegacySignature, time.Now())
	if err != nil || delivery == "" {
		return err
	}
	// Deliveries are kept past the window, so a replay is always refused.
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM http_route_deliveries WHERE route_id=$1 AND received_at<now()-interval '15 minutes'`, route.ID)
	tag, err := m.DB.Exec(r.Context(), `INSERT INTO http_route_deliveries(route_id,delivery) VALUES($1,$2) ON CONFLICT DO NOTHING`, route.ID, delivery)
	if err != nil {
		return errSignature
	}
	if tag.RowsAffected() == 0 {
		return errReplayed
	}
	return nil
}

// Limits.

// limiter keeps each route's request rate and the requests it is serving,
// per Core replica.
type limiter struct {
	mu     sync.Mutex
	routes map[string]*routeLimit
}

type routeLimit struct {
	tokens  float64
	last    time.Time
	running int
}

// acquire admits a request to a route: up to perMinute a minute (a token
// bucket holding a minute's worth) and concurrent at once; 0 is no limit.
// It returns how long to wait when refused, and release when admitted.
func (l *limiter) acquire(id string, perMinute, concurrent int, now time.Time) (release func(), wait time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.routes == nil {
		l.routes = map[string]*routeLimit{}
	}
	s := l.routes[id]
	if s == nil {
		// Chats limit per address and session too, so forget the idle
		// entries now and then; an idle bucket refills within a minute.
		if len(l.routes) >= 10000 {
			for k, v := range l.routes {
				if v.running == 0 && now.Sub(v.last) > 2*time.Minute {
					delete(l.routes, k)
				}
			}
		}
		s = &routeLimit{tokens: float64(perMinute), last: now}
		l.routes[id] = s
	}
	if perMinute > 0 {
		s.tokens = math.Min(float64(perMinute), s.tokens+now.Sub(s.last).Seconds()*float64(perMinute)/60)
		s.last = now
		if s.tokens < 1 {
			return nil, time.Duration((1 - s.tokens) * 60 / float64(perMinute) * float64(time.Second)), false
		}
	}
	if concurrent > 0 && s.running >= concurrent {
		return nil, time.Second, false
	}
	if perMinute > 0 {
		s.tokens--
	}
	s.running++
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			s.running--
			l.mu.Unlock()
		})
	}, 0, true
}

// Who runs go as.

// runner is who a route's run of an Action or Flow goes as, and the
// context to start it in. Routes for signed-in users run as the caller,
// who needs run access to the item; a caller who is not an administrator
// is raised for the run with the delegation recorded, which the worker
// checks again. Other routes run as their owner, raised the same way: an
// owner who is not an administrator needs run access to the item, and a
// route whose owner lost it answers 503 until someone saves it again.
func (m *Module) runner(ctx context.Context, r *http.Request, route Route, kind, id string) (context.Context, platform.User, int, error) {
	if route.Auth != "user" {
		u, err := m.owner(ctx, route)
		if err != nil {
			return ctx, u, 503, err
		}
		if u.Role == "admin" {
			return ctx, u, 0, nil
		}
		if level, found := workspaces.ItemLevel(ctx, m.DB, u, kind, id); !found || level < 2 {
			m.blocked(ctx, route, u, kind, id)
			return ctx, u, 503, errors.New("The route's owner can no longer run it")
		}
		ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: kind + ":" + id + ":execute", Role: u.Role})
		u.Role = "admin"
		return ctx, u, 0, nil
	}
	u := platform.CurrentUser(r)
	if u.ID == "" {
		return ctx, u, 401, errors.New("Please sign in")
	}
	if u.Role == "admin" {
		return ctx, u, 0, nil
	}
	if level, found := workspaces.ItemLevel(ctx, m.DB, u, kind, id); !found || level < 2 {
		return ctx, u, 403, errors.New("You need run access to this route's " + map[string]string{"action": "Action", "flow": "Flow"}[kind])
	}
	ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: kind + ":" + id + ":execute", Role: u.Role})
	u.Role = "admin"
	return ctx, u, 0, nil
}

// blocked records that a route's owner may no longer run what it starts.
func (m *Module) blocked(ctx context.Context, route Route, owner platform.User, kind, id string) {
	action := "route.run.blocked"
	if kind == "flow" {
		action = "flow.run.blocked"
	}
	_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: owner.Username, ActorID: owner.ID, Action: action, Resource: id, Outcome: "denied",
		Details: map[string]any{"route": route.ID, "reason": "the route's owner can no longer run it"}})
}
